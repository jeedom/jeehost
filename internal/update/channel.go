package update

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/lock"
)

type Channel string

const (
	Stable Channel = "stable"
	Beta   Channel = "beta"
)

func (c Channel) normalized() Channel {
	if c == "" {
		return Stable
	}
	return c
}

func (c Channel) Validate() error {
	if c.normalized() != Stable && c != Beta {
		return errors.New("canal de mise à jour invalide : stable ou beta attendu")
	}
	return nil
}

func ReadChannel(stateDir string) (Channel, error) {
	var settings struct {
		Channel Channel `json:"channel"`
	}
	err := atomicfile.ReadJSON(filepath.Join(stateDir, "update-channel.json"), &settings)
	if errors.Is(err, os.ErrNotExist) {
		return Stable, nil
	}
	if err != nil {
		return "", err
	}
	if settings.Channel == "" {
		return "", errors.New("canal de mise à jour absent du fichier de préférences")
	}
	return settings.Channel, settings.Channel.Validate()
}

// The atomic preference is shared by the CLI and UI. A running update keeps
// the channel it checked, even if the preference changes in another process.
func SaveChannel(stateDir, runtimeDir string, channel Channel) error {
	if err := channel.Validate(); err != nil {
		return err
	}
	l, err := lock.Acquire(filepath.Join(runtimeDir, "operation.lock"))
	if err != nil {
		return err
	}
	defer l.Close()
	return atomicfile.WriteJSON(filepath.Join(stateDir, "update-channel.json"), struct {
		Channel Channel `json:"channel"`
	}{channel.normalized()})
}
