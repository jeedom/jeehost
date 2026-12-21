// Package deploy owns the installation of one local Jeedom instance.
package deploy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/apikey"
	"github.com/jeedom/jeehost/internal/atomicfile"
)

const SettingsPath = "/etc/jeehost/jeedom.json"
const RegistryAuthPath = "/etc/jeehost/registry-auth.json"
const ContainerName = "jeehost-jeedom"
const HTMLVolume = "jeehost-jeedom-html"
const SQLVolume = "jeehost-jeedom-mysql"
const DefaultImage = "ghcr.io/jeedom/core:latest"

var containerIDPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var referencePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/[a-z0-9][a-z0-9/_.-]*(?::[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})$`)

type Settings struct {
	SchemaVersion int    `json:"schema_version"`
	Image         string `json:"image"`
	Timezone      string `json:"timezone"`
	HealthTimeout int    `json:"health_timeout_seconds"`
}

func DefaultSettings() Settings {
	tz := "UTC"
	if b, e := os.ReadFile("/etc/timezone"); e == nil {
		tz = strings.TrimSpace(string(b))
	} else if path, e := filepath.EvalSymlinks("/etc/localtime"); e == nil {
		if _, v, ok := strings.Cut(path, "/zoneinfo/"); ok {
			tz = v
		}
	}
	if _, e := time.LoadLocation(tz); e != nil {
		tz = "UTC"
	}
	return Settings{1, DefaultImage, tz, 600}
}
func (s Settings) Validate() error {
	if s.SchemaVersion != 1 || !referencePattern.MatchString(s.Image) || strings.Contains(s.Image, "..") || len(s.Image) > 512 {
		return errors.New("image invalide : référence explicite registre/dépôt:tag ou @sha256 requise")
	}
	if s.Timezone == "" || strings.Contains(s.Timezone, "..") || strings.HasPrefix(s.Timezone, "/") {
		return errors.New("fuseau horaire invalide")
	}
	if _, e := time.LoadLocation(s.Timezone); e != nil {
		return errors.New("fuseau horaire IANA inconnu")
	}
	if s.HealthTimeout < 30 || s.HealthTimeout > 1800 {
		return errors.New("délai de santé attendu entre 30 et 1800 secondes")
	}
	return nil
}
func LoadSettings(path string) (Settings, error) {
	var s Settings
	e := atomicfile.ReadJSON(path, &s)
	if errors.Is(e, os.ErrNotExist) {
		s = DefaultSettings()
		e = nil
	}
	if e != nil {
		return s, e
	}
	return s, s.Validate()
}
func Repository(ref string) string {
	if p, _, ok := strings.Cut(ref, "@"); ok {
		return p
	}
	i := strings.LastIndex(ref, ":")
	if i > strings.LastIndex(ref, "/") {
		return ref[:i]
	}
	return ref
}

type State struct {
	Resources        JeedomResources       `json:"resources"`
	LegacyPreloaded  *legacyPreloadedImage `json:"preloaded,omitempty"`
	APIKeyGeneration string                `json:"api_key_generation,omitempty"`
	SchemaVersion    int                   `json:"schema_version"`
	ID               string                `json:"id"`
	Settings         Settings              `json:"settings"`
	Phase            string                `json:"phase"`
	PinnedImage      string                `json:"pinned_image"`
	ImageID          string                `json:"image_id,omitempty"`
	ImageHistory     []PreviousImage       `json:"image_history,omitempty"`
	ContainerID      string                `json:"container_id,omitempty"`
	Mode             string                `json:"mode"`
	Desired          string                `json:"desired"`
	InstalledAt      *time.Time            `json:"installed_at,omitempty"`
	PreviousMode     string                `json:"previous_mode,omitempty"`
	PendingStop      bool                  `json:"pending_stop,omitempty"`
	Recovery         Recovery              `json:"recovery"`
	ImageChange      *ImageChange          `json:"image_change,omitempty"`
	HostChange       *HostChange           `json:"host_change,omitempty"`
	Reset            *ResetPlan            `json:"reset,omitempty"`
}

type HostChange struct {
	Repair       *RepairPlan `json:"repair,omitempty"`
	Mode         string      `json:"mode"`
	PreviousMode string      `json:"previous_mode,omitempty"`
	WasRunning   bool        `json:"was_running"`
}

// Kept with the old deployment until the replacement has passed its health check.
// A failed or interrupted operation is resumed explicitly with the same target.
type ImageChange struct {
	Strategy         string `json:"strategy,omitempty"`
	BackupID         string `json:"backup_id,omitempty"`
	BackupSHA256     string `json:"backup_sha256,omitempty"`
	ResetInstanceID  string `json:"reset_instance_id,omitempty"`
	Reference        string `json:"reference,omitempty"`
	APIBootRotation  bool   `json:"api_boot_rotation,omitempty"`
	APIKeyGeneration string `json:"api_key_generation,omitempty"`
	Target           string `json:"target"`
	ImageID          string `json:"image_id"`
	ContainerID      string `json:"container_id,omitempty"`
	Phase            string `json:"phase"`
	Mode             string `json:"mode"`
	PreviousMode     string `json:"previous_mode,omitempty"`
	WasRunning       bool   `json:"was_running"`
}

// Additive to schema 1: a 0.2 deployment starts with an empty recovery budget.
type Recovery struct {
	Failures     int       `json:"failures"`
	FailureSince time.Time `json:"failure_since"`
	Attempts     int       `json:"attempts"`
	NextAttempt  time.Time `json:"next_attempt"`
	GraceUntil   time.Time `json:"grace_until"`
	HealthySince time.Time `json:"healthy_since"`
	Suspended    bool      `json:"suspended"`
	Reason       string    `json:"reason,omitempty"`
	LastAttempt  time.Time `json:"last_attempt"`
	LastResult   string    `json:"last_result,omitempty"`
}

func (s State) Validate() error {
	return s.migrateAndValidate()
}

func (s *State) migrateAndValidate() error {
	if err := s.migrate(); err != nil {
		return err
	}
	if s.LegacyPreloaded != nil {
		if err := s.LegacyPreloaded.validate(); err != nil {
			return err
		}
		if s.PinnedImage == s.LegacyPreloaded.pinned() && s.ImageID != s.LegacyPreloaded.ImageID {
			return errors.New("identité préchargée différente du plan")
		}
		if Repository(s.LegacyPreloaded.Reference) != Repository(s.Settings.Image) {
			return errors.New("dépôt préchargé incohérent")
		}
	}
	if err := validateImageHistory(s.Settings.Image, s.ImageHistory); err != nil {
		return err
	}
	if !apikey.ValidGeneration(s.APIKeyGeneration) || (s.ImageChange != nil && !apikey.ValidGeneration(s.ImageChange.APIKeyGeneration)) {
		return errors.New("génération de clé API invalide")
	}
	if s.Reset != nil {
		if err := s.validateReset(); err != nil {
			return err
		}
	}
	if h := s.HostChange; h != nil {
		if h.Repair != nil && (!h.Repair.valid() || s.PendingStop || s.Reset != nil) {
			return errors.New("plan de dépannage invalide")
		}
		if s.ImageChange != nil || s.Mode != "maintenance" || s.Phase != "ready" || (h.Mode != "auto" && h.Mode != "manual" && h.Mode != "maintenance") || (h.PreviousMode != "" && h.PreviousMode != "auto" && h.PreviousMode != "manual") {
			return errors.New("plan de maintenance hôte invalide")
		}
	}
	if change := s.ImageChange; change != nil {
		if err := change.validateTransition(s.ID); err != nil {
			return err
		}
		if change.Reference != "" {
			if ref, err := ImageReference(s.Settings.Image, change.Reference); err != nil || ref != change.Reference {
				return errors.New("référence du remplacement invalide")
			}
		}
		ref, d, ok := strings.Cut(change.Target, "@")
		if !ok || ref != Repository(s.Settings.Image) || !digestPattern.MatchString(d) || !digestPattern.MatchString(change.ImageID) || !validImageChangePhase(change.Phase) || (change.ContainerID != "" && !containerIDPattern.MatchString(change.ContainerID)) || (change.Mode != "auto" && change.Mode != "manual" && change.Mode != "maintenance") || (change.PreviousMode != "" && change.PreviousMode != "auto" && change.PreviousMode != "manual") || s.Mode != "maintenance" || s.Phase != "ready" || (change.hasCandidate() && change.Phase != "creating" && change.ContainerID == "") {
			return errors.New("plan de remplacement d'image invalide ; fichier conservé")
		}
	}
	id, e := hex.DecodeString(s.ID)
	if e != nil || len(id) != 16 || s.Settings.Validate() != nil {
		return errors.New("état d'installation invalide ; fichier conservé")
	}
	validPhase := s.Phase == "planned" || s.Phase == "volumes-ready" || s.Phase == "created" || s.Phase == "ready"
	ref, d, ok := strings.Cut(s.PinnedImage, "@")
	if !validPhase || !ok || ref != Repository(s.Settings.Image) || !digestPattern.MatchString(d) {
		return errors.New("plan d'installation ou digest invalide ; fichier conservé")
	}
	if s.ImageID != "" && !digestPattern.MatchString(s.ImageID) {
		return errors.New("identifiant d'image invalide")
	}
	if (s.Phase != "planned" && s.ImageID == "") || ((s.Phase == "created" || s.Phase == "ready") && !containerIDPattern.MatchString(s.ContainerID)) {
		return errors.New("identifiants de déploiement incomplets")
	}
	if (s.Mode != "auto" && s.Mode != "manual" && s.Mode != "maintenance") || (s.Desired != "running" && s.Desired != "stopped") {
		return errors.New("mode ou état souhaité invalide")
	}
	if (s.PreviousMode != "" && s.PreviousMode != "auto" && s.PreviousMode != "manual") || s.Recovery.Attempts < 0 || s.Recovery.Attempts > MaxAttempts || s.Recovery.Failures < 0 || s.Recovery.Failures > ConfirmationSamples || len(s.Recovery.Reason) > 1024 || len(s.Recovery.LastResult) > 1024 {
		return errors.New("état de supervision invalide ; fichier conservé")
	}
	return nil
}
func LoadState(path string) (State, error) {
	var s State
	e := atomicfile.ReadJSON(path, &s)
	if e != nil {
		return s, e
	}
	e = s.migrateAndValidate()
	return s, e
}
func SaveState(path string, s State) error {
	if e := s.migrateAndValidate(); e != nil {
		return e
	}
	return atomicfile.WriteJSON(path, s)
}
func newID() (string, error) {
	b := make([]byte, 16)
	_, e := rand.Read(b)
	return hex.EncodeToString(b), e
}
func labels(id, role string) map[string]string {
	return map[string]string{"io.jeehost.managed": "true", "io.jeehost.instance": id, "io.jeehost.role": role}
}
func owned(actual map[string]string, id, role string) bool {
	for k, v := range labels(id, role) {
		if actual[k] != v {
			return false
		}
	}
	return true
}
func conflict(kind, name string) error {
	return fmt.Errorf("%s %s étranger ou modifié ; aucune adoption, suppression ou réinitialisation automatique", kind, name)
}
