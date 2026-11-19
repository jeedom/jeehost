package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
	"github.com/jeedom/jeego/internal/docker"
	"github.com/jeedom/jeego/internal/tasks"
)

type snapshotEngine interface {
	Snapshot(context.Context, string) (docker.Snapshot, error)
	Rename(context.Context, string, string) error
	CreateSnapshot(context.Context, string, json.RawMessage) (string, error)
}

type externalPlan struct {
	Original docker.Snapshot
	Spec     json.RawMessage
	NewID    string
}

func (p externalPlan) revision() string {
	h := sha256.Sum256([]byte(p.Original.ID + p.Original.Name + p.NewID))
	return hex.EncodeToString(h[:])
}
func (m *Manager) externalPlanPath() string {
	return filepath.Join(filepath.Dir(m.StatePath), "external-recreate.json")
}

func (m *Manager) loadExternalPlan() (externalPlan, error) {
	var p externalPlan
	if err := atomicfile.ReadJSON(m.externalPlanPath(), &p); err != nil {
		return p, err
	}
	var labels map[string]string
	_ = json.Unmarshal(p.Original.Config["Labels"], &labels)
	name := strings.TrimPrefix(p.Original.Name, "/")
	if !containerIDPattern.MatchString(p.Original.ID) || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(name) || name == ContainerName || name == MosquittoName || labels["io.jeego.managed"] != "" || labels[composeProjectLabel] != "" || !digestPattern.MatchString(p.Original.Image) || (p.NewID != "" && !containerIDPattern.MatchString(p.NewID)) {
		return p, errors.New("plan Docker invalide")
	}
	var spec struct {
		Image  string
		Labels map[string]string
	}
	if json.Unmarshal(p.Spec, &spec) != nil || spec.Image != p.Original.Image || spec.Labels["io.jeego.replacement"] != p.Original.ID {
		return p, errors.New("configuration de remplacement invalide")
	}
	return p, nil
}

func (m *Manager) recreateExternal(ctx context.Context, e Engine, c docker.Container, action string, p *tasks.Progress) error {
	engine, ok := e.(snapshotEngine)
	if !ok {
		return errors.New("recréation indépendante indisponible")
	}
	snapshot, err := engine.Snapshot(ctx, c.ID)
	if err != nil {
		return err
	}
	if snapshot.ID != c.ID || snapshot.Name != c.Name || snapshot.Image != c.Image {
		return errors.New("identité du conteneur modifiée")
	}
	spec, err := snapshot.RecreateSpec()
	if err != nil {
		return err
	}
	var definition map[string]json.RawMessage
	if json.Unmarshal(spec, &definition) != nil {
		return errors.New("configuration invalide")
	}
	var labels map[string]string
	_ = json.Unmarshal(definition["Labels"], &labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels["io.jeego.replacement"] = c.ID
	reference := labels["io.jeego.image-reference"]
	if reference == "" {
		reference = c.Config.Image
	}
	labels["io.jeego.image-reference"] = reference
	definition["Labels"], _ = json.Marshal(labels)
	if action == "update" {
		if err = p.Step("Téléchargement de l’image suivie par le conteneur"); err != nil {
			return err
		}
		image, err := e.InspectImage(ctx, c.Image)
		if err != nil {
			return err
		}
		pullReference := reference
		if m.automaticImages != nil {
			normalized, err := normalizedImageReference(reference)
			if err != nil {
				return err
			}
			manifest, err := m.resolveUpdateImage(ctx, e, normalized)
			if err != nil {
				return err
			}
			pullReference = Repository(normalized) + "@" + manifest.Digest
		}
		if err = e.Pull(ctx, pullReference, image.Architecture, p.Update); err != nil {
			return err
		}
		newImage, err := e.InspectImage(ctx, pullReference)
		if err != nil {
			return err
		}
		if !digestPattern.MatchString(newImage.ID) {
			return errors.New("nouvelle image Docker invalide")
		}
		// The plan must preserve the selected exact image across interruptions.
		snapshot.Image = newImage.ID
		definition["Image"], _ = json.Marshal(newImage.ID)
	}
	spec, err = json.Marshal(definition)
	if err != nil {
		return err
	}
	plan := externalPlan{Original: snapshot, Spec: spec}
	encoded, err := json.Marshal(plan)
	if err != nil || len(encoded) > (1<<20)-4096 {
		return errors.New("configuration trop volumineuse pour une reprise fiable ; aucun conteneur modifié")
	}
	if err = atomicfile.WriteJSON(m.externalPlanPath(), plan); err != nil {
		return err
	}
	return m.resumeExternal(ctx, e, p, plan)
}

func replacementMatches(c docker.Container, plan externalPlan) bool {
	return c.Config.Labels["io.jeego.replacement"] == plan.Original.ID && c.Name == plan.Original.Name && c.Image == plan.Original.Image && !externalProtected(c)
}

func (m *Manager) resumeExternal(ctx context.Context, e Engine, p *tasks.Progress, plan externalPlan) error {
	engine, ok := e.(snapshotEngine)
	if !ok {
		return errors.New("reprise Docker indisponible")
	}
	name := strings.TrimPrefix(plan.Original.Name, "/")
	backup := "jeego-recreate-" + plan.Original.ID[:12]
	if err := p.Step("Recréation du conteneur indépendant ; configuration privée et volumes conservés"); err != nil {
		return err
	}
	old, oldErr := e.Container(ctx, plan.Original.ID)
	if oldErr != nil && !errors.Is(oldErr, docker.ErrNotFound) {
		return oldErr
	}
	if oldErr == nil && (externalProtected(old) || externalControlled(old) || (old.Name != plan.Original.Name && old.Name != "/"+backup)) {
		return errors.New("ancien conteneur modifié ; reprise suspendue")
	}
	current, currentErr := e.Container(ctx, name)
	if currentErr != nil && !errors.Is(currentErr, docker.ErrNotFound) {
		return currentErr
	}
	if currentErr == nil && current.ID != plan.Original.ID {
		if !replacementMatches(current, plan) || (plan.NewID != "" && plan.NewID != current.ID) {
			return errors.New("nom du conteneur occupé par une autre ressource")
		}
		plan.NewID = current.ID
	}
	if plan.NewID == "" {
		if oldErr != nil {
			// Ni l’ancien conteneur ni un remplacement n’existent : le plan ne
			// peut plus rien restaurer et bloquerait toutes les autres opérations.
			return m.abandonExternalPlan(errors.New("ancien conteneur et remplacement absents ; plan de recréation abandonné, aucune recréation effectuée"))
		}
		if other, err := e.Container(ctx, backup); err == nil && other.ID != old.ID {
			return errors.New("nom temporaire déjà occupé")
		} else if err != nil && !errors.Is(err, docker.ErrNotFound) {
			return err
		}
		if old.State.Running || old.State.Restarting {
			if err := e.Stop(ctx, old.ID); err != nil {
				return err
			}
		}
		if old.Name != "/"+backup {
			if err := engine.Rename(ctx, old.ID, backup); err != nil {
				return err
			}
		}
		id, err := engine.CreateSnapshot(ctx, name, plan.Spec)
		if err != nil {
			return m.rollbackExternal(ctx, e, engine, plan, err)
		}
		plan.NewID = id
		if !containerIDPattern.MatchString(id) {
			return errors.New("identifiant de remplacement invalide ; reprise requise")
		}
		if err = atomicfile.WriteJSON(m.externalPlanPath(), plan); err != nil {
			return err
		}
	}
	replacement, err := e.Container(ctx, plan.NewID)
	if errors.Is(err, docker.ErrNotFound) && oldErr != nil {
		return m.abandonExternalPlan(errors.New("ancien conteneur et remplacement absents ; plan de recréation abandonné"))
	}
	if err != nil {
		return err
	}
	if !replacementMatches(replacement, plan) {
		return errors.New("identité du remplacement invalide")
	}
	if plan.Original.State.Running && !replacement.State.Running {
		if err = e.Start(ctx, replacement.ID); err != nil {
			if oldErr != nil {
				// L’ancien conteneur n’existe plus : le remplacement est la seule
				// copie de la configuration. Le conserver plutôt que le supprimer.
				return m.abandonExternalPlan(fmt.Errorf("ancien conteneur absent ; remplacement conservé mais non démarré : %w", err))
			}
			return m.rollbackExternal(ctx, e, engine, plan, err)
		}
	}
	if oldErr == nil {
		if err = e.RemoveContainer(ctx, old.ID); err != nil {
			return err
		}
	}
	if err = os.Remove(m.externalPlanPath()); err != nil {
		return err
	}
	return p.Step("Conteneur recréé ; volumes conservés")
}

func (m *Manager) rollbackExternal(ctx context.Context, e Engine, engine snapshotEngine, plan externalPlan, cause error) error {
	// A cancelled operation still gets a short, bounded attempt to restore the
	// old name. Otherwise the private plan remains available for explicit resume.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	// Sans ancien conteneur, aucun retour n’est possible : ne jamais supprimer
	// le remplacement, qui reste la seule copie de la configuration.
	if _, err := e.Container(ctx, plan.Original.ID); errors.Is(err, docker.ErrNotFound) {
		if plan.NewID != "" {
			if _, err := e.Container(ctx, plan.NewID); err == nil {
				return m.abandonExternalPlan(fmt.Errorf("ancien conteneur absent ; remplacement conservé : %w", cause))
			}
		}
		return errors.New("ancien conteneur absent ; reprise manuelle requise")
	} else if err != nil {
		return errors.New("remplacement échoué ; reprise manuelle requise")
	}
	if plan.NewID != "" {
		c, err := e.Container(ctx, plan.NewID)
		if err != nil && !errors.Is(err, docker.ErrNotFound) {
			return errors.New("remplacement échoué ; reprise manuelle requise")
		}
		if err == nil {
			if !replacementMatches(c, plan) {
				return errors.New("remplacement différent ; reprise suspendue")
			}
			if c.State.Running {
				if err = e.Stop(ctx, c.ID); err != nil {
					return err
				}
			}
			if err = e.RemoveContainer(ctx, c.ID); err != nil {
				return err
			}
		}
	}
	if err := engine.Rename(ctx, plan.Original.ID, strings.TrimPrefix(plan.Original.Name, "/")); err != nil {
		return errors.New("remplacement échoué ; relancez Recréer pour terminer")
	}
	if plan.Original.State.Running {
		if err := e.Start(ctx, plan.Original.ID); err != nil {
			return errors.New("ancien conteneur restauré ; démarrage à reprendre")
		}
	}
	if err := os.Remove(m.externalPlanPath()); err != nil {
		return err
	}
	return cause
}

// abandonExternalPlan retire un plan devenu sans objet pour débloquer les
// autres opérations, et conserve l’erreur explicite destinée à l’utilisateur.
func (m *Manager) abandonExternalPlan(cause error) error {
	if err := os.Remove(m.externalPlanPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return cause
}
