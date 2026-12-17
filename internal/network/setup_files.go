package network

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

func (m *Manager) fileImage(path string) (fileImage, error) {
	f, err := os.Lstat(m.path(path))
	if errors.Is(err, os.ErrNotExist) {
		return fileImage{Kind: "absent"}, nil
	}
	if err != nil {
		return fileImage{}, err
	}
	if f.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(m.path(path))
		return fileImage{Kind: "link", Link: target}, err
	}
	if !f.Mode().IsRegular() || f.Size() > 64<<10 {
		return fileImage{}, fmt.Errorf("fichier réseau non régulier ou trop volumineux : %s", path)
	}
	b, err := os.ReadFile(m.path(path))
	return fileImage{Kind: "file", Data: b, Mode: uint32(f.Mode().Perm())}, err
}
func sameImage(a, b fileImage) bool {
	return a.Kind == b.Kind && a.Link == b.Link && a.Mode == b.Mode && bytes.Equal(a.Data, b.Data)
}
func (m *Manager) writeImage(path string, image fileImage) error {
	full := m.path(path)
	dir := filepath.Dir(full)
	if image.Kind == "file" {
		return atomicfile.Write(full, image.Data, os.FileMode(image.Mode))
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if image.Kind == "link" {
		f, err := os.CreateTemp(dir, ".jeehost-link-*")
		if err != nil {
			return err
		}
		tmp := f.Name()
		f.Close()
		os.Remove(tmp)
		defer os.Remove(tmp)
		if err = os.Symlink(image.Link, tmp); err != nil {
			return err
		}
		if err = os.Rename(tmp, full); err != nil {
			return err
		}
	} else if image.Kind == "absent" {
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		return errors.New("type de fichier réseau invalide")
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Intent is durable before replacement. Retrying accepts either side of our
// interrupted write, never a third-party revision.
func (m *Manager) target(s *setupState, path string, after fileImage) error {
	if !setupPathAllowed(path, s.ID) {
		return errors.New("cible de migration interdite")
	}
	for i := range s.Files {
		f := &s.Files[i]
		if f.Path == path {
			current, err := m.fileImage(path)
			if err != nil {
				return err
			}
			known := sameImage(current, f.After) || sameImage(current, f.Before)
			for _, old := range f.Previous {
				known = known || sameImage(current, old)
			}
			if !known {
				return fmt.Errorf("fichier modifié par un tiers, conservé : %s", path)
			}
			if !sameImage(f.After, after) {
				found := false
				for _, old := range f.Previous {
					found = found || sameImage(old, f.After)
				}
				if !found {
					if len(f.Previous) >= 4 {
						return errors.New("trop de transitions de migration réseau")
					}
					f.Previous = append(f.Previous, f.After)
				}
				f.After = after
				if err = m.saveSetup(s); err != nil {
					return err
				}
			}
			if sameImage(current, f.After) {
				return nil
			}
			return m.writeImage(path, after)
		}
	}
	before, err := m.fileImage(path)
	if err != nil {
		return err
	}
	s.Files = append(s.Files, setupFile{Path: path, Before: before, After: after})
	if err = m.saveSetup(s); err != nil {
		return err
	}
	return m.writeImage(path, after)
}
func (m *Manager) verifySetupSources(s *setupState) error {
	ifupSources := map[string]bool{}
	for _, r := range s.Sources {
		if strings.HasPrefix(r.Path, "/etc/network/") {
			ifupSources[r.Path] = true
		}
	}
	if len(ifupSources) > 0 {
		files, err := m.ifupFiles()
		if err != nil || len(files) != len(ifupSources) {
			return errors.New("liste des sources ifupdown modifiée ; préparation suspendue")
		}
		for _, path := range files {
			if !ifupSources[path] {
				return errors.New("nouvelle source ifupdown ; préparation suspendue")
			}
		}
	}
	for _, r := range s.Sources {
		if strings.HasSuffix(r.Path, ".network") {
			for _, base := range []string{"/etc/systemd/network", "/run/systemd/network", "/usr/lib/systemd/network"} {
				matches, err := filepath.Glob(m.path(filepath.Join(base, filepath.Base(r.Path)+".d", "*.conf")))
				if err != nil || len(matches) > 0 {
					return errors.New("drop-in networkd ajouté ; préparation suspendue")
				}
			}
		}
		text, err := m.sourceFile(r.Path)
		if err != nil || digest([]byte(text)) != r.Hash {
			return errors.New("configuration source modifiée ; installation réseau suspendue avant désactivation")
		}
	}
	return nil
}
func (m *Manager) setupClock() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}
