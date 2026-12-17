package host

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

type HostnameRequest struct {
	Hostname string `json:"hostname"`
}

func (r HostnameRequest) Validate() error {
	n := r.Hostname
	if len(n) > 64 || n != strings.ToLower(n) || strings.HasSuffix(n, ".") || !validDNSName(n) || net.ParseIP(n) != nil || n == "localhost" || strings.HasSuffix(n, ".localhost") || n == "localhost.localdomain" {
		return errors.New("nom d’hôte invalide : 1 à 64 caractères, lettres minuscules, chiffres, tirets et points ; sans espace, adresse IP ni localhost")
	}
	return nil
}

// ConfigureHostname persists the static hostname and applies it immediately.
// The caller holds the shared operation lock. Only Debian's local 127.0.1.1
// mappings are updated; unrelated addresses and aliases remain untouched.
func (c *Controller) ConfigureHostname(ctx context.Context, r HostnameRequest) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if err := c.check(); err != nil {
		return err
	}
	path := filepath.Join(c.Root, "etc/hosts")
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fichier hosts non régulier ; modification refusée")
	}
	oldHosts, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	oldStatic, err := c.command(ctx, "hostnamectl", "--static", "status")
	if err != nil {
		return err
	}
	oldTransient, err := c.command(ctx, "hostnamectl", "--transient", "status")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, []byte(hostsWithHostname(string(oldHosts), r.Hostname)), info.Mode().Perm()); err != nil {
		return err
	}
	if _, err := c.command(ctx, "hostnamectl", "--static", "--transient", "--no-ask-password", "set-hostname", "--", r.Hostname); err != nil {
		// hostnamectl can fail after changing one hostname. Restore both names
		// and the hosts file, even if the task context has expired.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, staticErr := c.command(rollbackCtx, "hostnamectl", "--static", "--no-ask-password", "set-hostname", "--", strings.TrimSpace(string(oldStatic)))
		_, transientErr := c.command(rollbackCtx, "hostnamectl", "--transient", "--no-ask-password", "set-hostname", "--", strings.TrimSpace(string(oldTransient)))
		return errors.Join(err, staticErr, transientErr, atomicfile.Write(path, oldHosts, info.Mode().Perm()))
	}
	return nil
}

func hostsWithHostname(content, hostname string) string {
	short, _, _ := strings.Cut(hostname, ".")
	names := []string{hostname}
	if short != hostname {
		names = append(names, short)
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	found := false
	for i, line := range lines {
		mapping, comment, commented := strings.Cut(line, "#")
		fields := strings.Fields(mapping)
		if len(fields) == 0 || fields[0] != "127.0.1.1" {
			continue
		}
		found = true
		aliases := append([]string{}, names...)
		oldShort := ""
		if len(fields) > 1 {
			oldShort, _, _ = strings.Cut(fields[1], ".")
		}
		for j, alias := range fields {
			if j < 2 {
				continue
			}
			if !strings.EqualFold(alias, oldShort) && !strings.EqualFold(alias, hostname) && !strings.EqualFold(alias, short) {
				aliases = append(aliases, alias)
			}
		}
		lines[i] = "127.0.1.1\t" + strings.Join(aliases, " ")
		if commented {
			lines[i] += "\t#" + comment
		}
	}
	if !found {
		lines = append(lines, "127.0.1.1\t"+strings.Join(names, " "))
	}
	return strings.Join(lines, "\n") + "\n"
}
