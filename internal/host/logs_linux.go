package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

type JournalSource struct {
	ID    string
	Label string
	args  []string
}

var journalSources = []JournalSource{
	{ID: "system", Label: "Système · toutes les unités"},
	{ID: "kernel", Label: "Système · noyau", args: []string{"--dmesg"}},
	{ID: "network", Label: "Réseau et secours 4G", args: networkJournalUnits},
	{ID: "jeehost", Label: "Service Jeehost", args: []string{"--unit=jeehost.service"}},
	{ID: "docker", Label: "Moteur Docker", args: []string{"--unit=docker.service"}},
}

func JournalSources() []JournalSource { return slices.Clone(journalSources) }

func journalSource(id string) *JournalSource {
	for i := range journalSources {
		if journalSources[i].ID == id {
			return &journalSources[i]
		}
	}
	return nil
}

func IsJournalSource(id string) bool { return journalSource(id) != nil }

func journalArgs(source string, args []string) ([]string, error) {
	item := journalSource(source)
	if item == nil {
		return nil, errors.New("source de journaux système inconnue")
	}
	return append(args, item.args...), nil
}

// ExportLogs reads newest entries first, so the byte cap never selects an old
// prefix of a huge journal. Live polling keeps its separate, smaller budget.
func (c *Controller) ExportLogs(ctx context.Context, source string) (logs.Snapshot, error) {
	args, err := journalArgs(source, []string{"--no-pager", "--quiet", "--all", "--lines=all", "--reverse", "--output=short-iso-precise"})
	if err != nil {
		return logs.Snapshot{}, err
	}
	if err := c.check(); err != nil {
		return logs.Snapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if c.LogExportRun != nil {
		return c.LogExportRun(ctx, args...)
	}
	return journalExportCommand(ctx, args...)
}

type journalPrefix struct {
	data []byte
	full bool
}

func (b *journalPrefix) Write(p []byte) (int, error) {
	n := min(len(p), logs.ExportMaxBytes-len(b.data))
	b.data = append(b.data, p[:n]...)
	if n < len(p) {
		b.full = true
		return n, io.EOF
	}
	return n, nil
}
func journalExportCommand(ctx context.Context, args ...string) (logs.Snapshot, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_URLIFY=0")
	cmd.WaitDelay = time.Second
	var out journalPrefix
	var stderr logs.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return logs.Snapshot{}, ctx.Err()
	}
	if err != nil && !out.full {
		return logs.Snapshot{}, errors.New("lecture du journal système impossible")
	}
	text := string(out.data)
	if out.full {
		// A cut entry may lack the end of a credential; omit that partial line.
		if i := strings.LastIndexByte(text, '\n'); i >= 0 {
			text = text[:i+1]
		} else {
			text = "[Ligne trop longue omise]\n"
		}
	}
	return logs.Snapshot{Logs: text, Truncated: out.full}, nil
}

func (c *Controller) Logs(ctx context.Context, source string) (logs.Snapshot, error) {
	args, err := journalArgs(source, []string{"--no-pager", "--quiet", "--all", "--lines=" + strconv.Itoa(logs.Lines), "--output=short-iso-precise"})
	if err != nil {
		return logs.Snapshot{}, err
	}
	if err := c.check(); err != nil {
		return logs.Snapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	run := c.LogRun
	if run == nil {
		run = journalCommand
	}
	return run(ctx, args...)
}

// Jeehost supplies the failover decisions; the daemons supply link/modem details.
var networkJournalUnits = []string{"--unit=jeehost.service", "--unit=NetworkManager.service", "--unit=ModemManager.service", "--unit=systemd-resolved.service", "--unit=wpa_supplicant.service", "--unit=wpa_supplicant@*.service", "--unit=wpa_supplicant-nl80211@*.service"}

func journalCommand(ctx context.Context, args ...string) (logs.Snapshot, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_URLIFY=0")
	cmd.WaitDelay = time.Second
	var out, stderr logs.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return logs.Snapshot{}, fmt.Errorf("lecture du journal système : %w : %.500s", err, strings.TrimSpace(stderr.Snapshot().Logs))
	}
	return out.Snapshot(), nil
}
