package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

type ImageStatus struct {
	Status           string    `json:"status"`
	Reference        string    `json:"reference"`
	Platform         string    `json:"platform"`
	Active           string    `json:"active"`
	Available        string    `json:"available,omitempty"`
	AvailableVersion string    `json:"available_version,omitempty"`
	IndexDigest      string    `json:"index_digest,omitempty"`
	CheckedAt        time.Time `json:"checked_at"`
	Error            string    `json:"error,omitempty"`
}

func (m *Manager) imageStatusPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "image-check.json")
}
func (m *Manager) ImageStatus() *ImageStatus {
	var r ImageStatus
	if atomicfile.ReadJSON(m.imageStatusPath(), &r) != nil {
		return nil
	}
	return &r
}

func (m *Manager) ImageCheckWork() tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		r := ImageStatus{Status: "unknown", Platform: "linux/" + m.Arch, CheckedAt: m.Now()}
		defer func() {
			if result != nil {
				r.Error = result.Error()
			}
			result = errors.Join(result, atomicfile.WriteJSON(m.imageStatusPath(), r))
		}()
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		r.Reference = s.Settings.Image
		r.Active = s.PinnedImage
		if s.Phase != "ready" || s.ImageChange != nil || s.HostChange != nil || s.Reset != nil {
			return errors.New("installation incomplète ou maintenance en attente")
		}
		e, _, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		c, err := e.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, s); err != nil {
			return err
		}
		if err = p.Step("Recherche distante du manifeste pour " + r.Platform); err != nil {
			return err
		}
		active, err := m.activeManifest(ctx, e, s.PinnedImage, s.ImageID)
		if err != nil {
			return err
		}
		if !active.MatchesImageID(s.ImageID) {
			return errors.New("le manifeste actif ne correspond pas à l'image déployée")
		}
		remote, err := e.ResolvePlatform(ctx, s.Settings.Image, m.Arch)
		if err != nil {
			return err
		}
		r.Active = Repository(s.Settings.Image) + "@" + active.Digest
		r.Available = Repository(s.Settings.Image) + "@" + remote.Digest
		r.IndexDigest = remote.IndexDigest
		if imageVersionPattern.MatchString(remote.Version) {
			r.AvailableVersion = remote.Version
		}
		r.Status = "current"
		if active.Digest != remote.Digest {
			r.Status = "available"
		}
		return p.Step(map[string]string{"current": "Image à jour", "available": "Mise à jour d'image disponible"}[r.Status] + " : " + r.Available)
	}
}

func replacementState(s State) State {
	if change := s.ImageChange; change != nil {
		if change.ResetInstanceID != "" {
			s.ID = change.ResetInstanceID
		}
		s.PinnedImage = change.Target
		s.ImageID = change.ImageID
		s.ContainerID = change.ContainerID
		s.APIKeyGeneration = change.APIKeyGeneration
		if change.Reference != "" {
			s.Settings.Image = change.Reference
		}
	}
	return s
}

func (m *Manager) ImageUpdateWork(force bool) tasks.Work {
	return m.replaceImageWork(replacementOptions{force: force})
}

// RecreateAPIWork reuses the persisted replacement workflow and the current
// local image. Enabling or rotating API access never updates the image.
func (m *Manager) RecreateAPIWork(rotate bool) tasks.Work {
	return m.replaceImageWork(replacementOptions{force: true, local: true, rotate: rotate})
}

type replacementOptions struct {
	force, local, rotate, boot bool
	version                    string
	revert                     string
	strategy, instanceID       string
}

func (m *Manager) replaceImageWork(options replacementOptions) tasks.Work {
	return func(ctx context.Context, p *tasks.Progress) (result error) {
		if m.Reason != "" {
			return errors.New(m.Reason)
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
		defer cancel()
		s, err := LoadState(m.StatePath)
		if err != nil {
			return err
		}
		if options.instanceID != "" && options.instanceID != s.ID {
			return errors.New("installation modifiée depuis la confirmation ; actualisez la page")
		}
		if s.Phase != "ready" || s.PendingStop || s.HostChange != nil || s.Reset != nil {
			return errors.New("terminez l'installation, l'arrêt demandé ou la maintenance hôte avant de remplacer l'image")
		}
		reference, err := ImageReference(s.Settings.Image, options.version)
		if err != nil {
			return err
		}
		var previous PreviousImage
		if options.revert != "" {
			previous, err = findPreviousImage(s.ImageHistory, options.revert)
			if err != nil {
				return err
			}
			reference = previous.Reference
			if s.ImageChange != nil && s.ImageChange.Target != previous.PinnedImage {
				return errors.New("remplacement en attente : reprenez la cible enregistrée")
			}
		}
		if s.ImageChange != nil && options.version != "" {
			chosen := s.ImageChange.Reference
			if chosen == "" {
				chosen = s.Settings.Image
			}
			if reference != chosen {
				return errors.New("remplacement en attente : reprenez la cible enregistrée")
			}
		}
		e, v, err := m.connectEngine(ctx)
		if err != nil {
			return err
		}
		defer e.Close()
		if v.Arch != m.Arch {
			return errors.New("architecture Docker différente de Jeego")
		}
		if s.ImageChange == nil {
			c, err := e.Container(ctx, ContainerName)
			if err != nil {
				return err
			}
			if err = m.validateContainer(c, s); err != nil {
				return err
			}
			if c.State.Paused || c.State.Restarting {
				return errors.New("conteneur en pause ou en relance ; réessayez après stabilisation")
			}
			if err = m.checkAPIKeyFile(); err != nil {
				return err
			}
			if err = m.checkStorage(ctx, e, s); err != nil {
				return err
			}
			target, imageID := s.PinnedImage, s.ImageID
			if options.revert != "" {
				image, err := m.preparePreviousImage(ctx, e, previous, p)
				if err != nil {
					return err
				}
				if len(image.Config.Healthcheck.Test) == 0 || image.Config.Healthcheck.Test[0] == "NONE" {
					return errors.New("image précédente sans contrôle de santé")
				}
				target, imageID = previous.PinnedImage, previous.ImageID
			} else if !options.local {
				remote, err := m.resolveUpdateImage(ctx, e, reference)
				if err != nil {
					return err
				}
				if !digestPattern.MatchString(remote.Digest) || !digestPattern.MatchString(remote.ConfigDigest) {
					return errors.New("manifeste de plateforme invalide")
				}
				if !options.force {
					active, err := m.activeManifest(ctx, e, s.PinnedImage, s.ImageID)
					if err != nil {
						return err
					}
					if !active.MatchesImageID(s.ImageID) {
						return errors.New("identité du manifeste actif incohérente")
					}
					if active.Digest == remote.Digest && options.strategy != ImageRestore {
						if reference != s.Settings.Image {
							s.Settings.Image = reference
							if err = atomicfile.WriteJSON(m.SettingsPath, s.Settings); err != nil {
								return err
							}
							if err = SaveState(m.StatePath, s); err != nil {
								return err
							}
							if err = os.Remove(m.imageStatusPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
								return err
							}
						}
						return p.Step("Image déjà à jour ; référence enregistrée sans recréation")
					}
				}
				target = Repository(reference) + "@" + remote.Digest
				info, err := e.Info(ctx)
				if err != nil {
					return err
				}
				if err = m.CheckSpace(info.DockerRootDir); err != nil {
					return err
				}
				if err = p.Step("Téléchargement préalable, instance conservée active : " + target); err != nil {
					return err
				}
				if err = e.Pull(ctx, target, m.Arch, p.Update); err != nil {
					return err
				}
				image, err := e.InspectImage(ctx, target)
				if err != nil {
					return err
				}
				if !remote.MatchesImageID(image.ID) || image.Os != "linux" || image.Architecture != m.Arch || len(image.Config.Healthcheck.Test) == 0 || image.Config.Healthcheck.Test[0] == "NONE" {
					return errors.New("image téléchargée incompatible ou sans contrôle de santé")
				}
				imageID = image.ID
			}
			// Revalidate after a potentially long pull, before any interruption.
			c, err = e.Container(ctx, ContainerName)
			if err != nil {
				return err
			}
			if err = m.validateContainer(c, s); err != nil {
				return err
			}
			if err = m.checkStorage(ctx, e, s); err != nil {
				return err
			}
			generation := s.APIKeyGeneration
			if options.rotate {
				generation, err = newID()
				if err != nil {
					return err
				}
			}
			wasRunning := c.State.Running || (s.Mode == "auto" && s.Desired == "running")
			if options.boot {
				wasRunning = c.State.Running || bootEligible(s)
			}
			s.ImageChange = &ImageChange{Reference: reference, Target: target, ImageID: imageID, Phase: "prepared", Mode: s.Mode, PreviousMode: s.PreviousMode, WasRunning: wasRunning, APIKeyGeneration: generation, APIBootRotation: options.boot}
			s.ImageChange.Strategy = options.strategy
			if options.strategy == ImageBackup || options.strategy == ImageRestore {
				s.ImageChange.BackupID, err = newID()
				if err != nil {
					return err
				}
			}
			if options.strategy == ImageRestore {
				s.ImageChange.ResetInstanceID, err = newID()
				if err != nil {
					return err
				}
			}
			s.Mode = "maintenance"
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
		}
		change := s.ImageChange
		committed := false
		if err = p.Step("Plan conservé : ancien " + s.PinnedImage + " ; cible " + change.Target); err != nil {
			return err
		}
		defer func() {
			if result != nil && !committed {
				result = errors.Join(result, p.Step("Maintenance conservée ; reprenez le changement d’image pour continuer le plan enregistré."))
			}
		}()
		image, err := e.InspectImage(ctx, replacementState(s).localImageReference())
		if err != nil {
			return fmt.Errorf("image cible locale inaccessible ; aucun changement de cible : %w", err)
		}
		if image.ID != change.ImageID || image.Os != "linux" || image.Architecture != m.Arch {
			return errors.New("identité de l'image cible modifiée")
		}
		if change.Phase == "prepared" && (change.Strategy == ImageBackup || change.Strategy == ImageRestore) {
			if err = m.backupImage(ctx, e, &s, p); err != nil {
				return err
			}
		}
		if change.Phase == "prepared" || change.Phase == "removing" {
			c, err := e.Container(ctx, ContainerName)
			if errors.Is(err, docker.ErrNotFound) && change.Phase == "removing" {
				// The previous process may have died after DELETE succeeded.
			} else {
				if err != nil {
					return err
				}
				if err = m.validateContainer(c, s); err != nil {
					return err
				}
				if err = m.checkStorage(ctx, e, s); err != nil {
					return err
				}
				if c.State.Paused {
					return errors.New("conteneur en pause ; arrêt propre impossible")
				}
				if err = m.syncPolicy(ctx, e, c, s); err != nil {
					return err
				}
				if err = p.Step("Arrêt propre de Jeedom et MariaDB (90 s maximum)"); err != nil {
					return err
				}
				if c.State.Running || c.State.Restarting {
					if err = e.Stop(ctx, c.ID); err != nil {
						return err
					}
				}
				c, err = e.Container(ctx, ContainerName)
				if err != nil {
					return err
				}
				if err = m.validateContainer(c, s); err != nil {
					return err
				}
				if c.State.Running || c.State.Restarting {
					return errors.New("arrêt du conteneur non confirmé ; suppression refusée")
				}
				change.Phase = "removing"
				if err = SaveState(m.StatePath, s); err != nil {
					return err
				}
				if err = e.RemoveContainer(ctx, c.ID); err != nil {
					return err
				}
			}
			change.Phase = "creating"
			if change.Strategy == ImageRestore {
				change.Phase = "removing-html"
			}
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
		}
		if change.Strategy == ImageRestore {
			if err = m.resetImageVolumes(ctx, e, &s, p); err != nil {
				return err
			}
		}
		candidate := replacementState(s)
		if change.Phase == "creating" {
			c, err := e.Container(ctx, ContainerName)
			if errors.Is(err, docker.ErrNotFound) {
				candidate.ContainerID = ""
				if err = m.checkStorage(ctx, e, candidate); err != nil {
					return err
				}
				message := "Recréation du conteneur ; volumes HTML et SQL conservés"
				if change.Strategy == ImageRestore {
					message = "Installation de la nouvelle image sur des volumes Jeedom vierges"
				}
				if err = p.Step(message); err != nil {
					return err
				}
				id, err := m.createJeedom(ctx, e, candidate)
				if err != nil {
					return err
				}
				change.ContainerID = id
				c, err = e.Container(ctx, ContainerName)
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			candidate = replacementState(s)
			if err = m.validateContainer(c, candidate); err != nil {
				return err
			}
			change.ContainerID = c.ID
			change.Phase = "created"
			if err = SaveState(m.StatePath, s); err != nil {
				return err
			}
			candidate = replacementState(s)
		}
		if err = m.checkStorage(ctx, e, candidate); err != nil {
			return err
		}
		c, err := e.Container(ctx, ContainerName)
		if err != nil {
			return err
		}
		if err = m.validateContainer(c, candidate); err != nil {
			return err
		}
		// Respect a stopped instance, including manual/maintenance operation.
		if change.WasRunning || (change.Strategy == ImageRestore && change.Phase != "stopping") {
			if !c.State.Running {
				if err = m.CheckPort(); err != nil {
					return err
				}
				if change.Phase == "created" {
					change.Phase = "started"
				}
				if err = SaveState(m.StatePath, s); err != nil {
					return err
				}
				if err = e.Start(ctx, c.ID); err != nil {
					return err
				}
			}
			if err = p.Step("Attente de la santé de la nouvelle image ; aucun retour automatique vers l'ancienne"); err != nil {
				return err
			}
			// An interrupted restore may have stopped Jeedom or left its SQL
			// temporarily incomplete. It must be retried before requiring health.
			if change.Phase != "restoring" {
				if err = m.waitHealthy(ctx, e, candidate); err != nil {
					return err
				}
			}
		} else if c.State.Running {
			if change.Phase != "stopping" {
				return errors.New("conteneur démarré de façon inattendue ; vérification requise")
			}
		}
		if change.Strategy == ImageRestore {
			if change.Phase != "restored" && change.Phase != "stopping" {
				change.Phase = "restoring"
				if err = SaveState(m.StatePath, s); err != nil {
					return err
				}
				if err = m.restoreImageBackup(ctx, e, s, p); err != nil {
					return err
				}
				change.Phase = "restored"
				if err = SaveState(m.StatePath, s); err != nil {
					return err
				}
				if err = m.waitHealthy(ctx, e, candidate); err != nil {
					return err
				}
			}
			if !change.WasRunning {
				change.Phase = "stopping"
				if err = SaveState(m.StatePath, s); err != nil {
					return err
				}
				if err = e.Stop(ctx, c.ID); err != nil {
					return err
				}
				c, err = e.Container(ctx, ContainerName)
				if err != nil {
					return err
				}
				if err = m.validateContainer(c, candidate); err != nil {
					return err
				}
				if c.State.Running || c.State.Restarting {
					return errors.New("arrêt après restauration non confirmé ; maintenance conservée")
				}
			}
		}
		candidate.Mode, candidate.PreviousMode = change.Mode, change.PreviousMode
		candidate.ImageChange = nil
		candidate.ImageHistory = rememberImage(s.ImageHistory, PreviousImage{Reference: s.Settings.Image, PinnedImage: s.PinnedImage, ImageID: s.ImageID}, candidate.PinnedImage)
		candidate.Recovery = Recovery{GraceUntil: m.Now().Add(time.Duration(s.Settings.HealthTimeout) * time.Second), LastResult: "Image remplacée ; données et état souhaité conservés"}
		if change.Strategy == ImageRestore {
			candidate.Recovery.LastResult = "Image remplacée ; données réinitialisées et sauvegarde Jeedom restaurée"
		}
		if change.APIBootRotation {
			candidate.Recovery = s.Recovery
			if change.WasRunning {
				candidate.Recovery.GraceUntil = m.Now().Add(time.Duration(s.Settings.HealthTimeout) * time.Second)
			}
		}
		if err = atomicfile.WriteJSON(m.SettingsPath, candidate.Settings); err != nil {
			return err
		}
		if err = SaveState(m.StatePath, candidate); err != nil {
			return err
		}
		committed = true
		if change.Strategy == ImageRestore {
			if err = m.seedBoot(candidate); err != nil {
				return err
			}
		}
		if err = m.syncPolicy(ctx, e, c, candidate); err != nil {
			return err
		}
		if err = os.Remove(m.imageStatusPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if change.BackupSHA256 != "" {
			// The normal Jeedom backup (or its restored local copy) remains
			// available. Only the temporary copy outside the volumes is removed.
			if err = os.Remove(m.imageBackupPath(change)); err != nil && !errors.Is(err, os.ErrNotExist) {
				if err = p.Step("Changement terminé ; copie de sauvegarde protégée conservée sur l’hôte"); err != nil {
					return err
				}
			}
		}
		if !change.WasRunning {
			return p.Step("Image recréée ; Jeedom reste arrêté. Santé à vérifier au prochain démarrage explicite.")
		}
		return p.Step(candidate.Recovery.LastResult)
	}
}

// LatestImageStatus merges the dedicated and periodic checks for the active installation.
func (m *Manager) LatestImageStatus(state *State, images ImageUpdatesStatus) *ImageStatus {
	var result *ImageStatus
	if state == nil {
		return nil
	}
	if check := m.ImageStatus(); check != nil && check.Reference == state.Settings.Image && check.Active == state.PinnedImage {
		result = check
	}
	if check, ok := images.Targets["jeedom"]; ok && (result == nil || !check.CheckedAt.Before(result.CheckedAt)) {
		result = &ImageStatus{Status: check.Status, Platform: "linux/" + m.Arch, CheckedAt: check.CheckedAt, Error: check.Error,
			Reference: state.Settings.Image, Active: state.PinnedImage}
		if manifest, ok := check.Images[state.Settings.Image]; ok {
			result.Available = Repository(state.Settings.Image) + "@" + manifest.Digest
			if imageVersionPattern.MatchString(manifest.Version) {
				result.AvailableVersion = manifest.Version
			}
		}
	}
	return result
}
