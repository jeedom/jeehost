// Package host observes the host and controls explicitly requested host operations.
package host

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type Docker struct {
	State      string `json:"state"`
	Version    string `json:"version,omitempty"`
	APIVersion string `json:"api_version,omitempty"`
	Detail     string `json:"detail"`
}

type Info struct {
	Name           string    `json:"name"`
	MachineType    string    `json:"machine_type"`
	Model          string    `json:"model,omitempty"`
	Distribution   string    `json:"distribution"`
	Release        string    `json:"release"`
	Architecture   string    `json:"architecture"`
	Supported      bool      `json:"supported"`
	Systemd        bool      `json:"systemd"`
	FreeBytes      uint64    `json:"free_bytes"`
	TotalBytes     uint64    `json:"total_bytes"`
	UsedBytes      uint64    `json:"used_bytes"`
	StoragePath    string    `json:"storage_path"`
	Resources      Resources `json:"resources"`
	RebootRequired bool      `json:"reboot_required"`
	Docker         Docker    `json:"docker"`
	CheckedAt      time.Time `json:"checked_at"`
}

func OSRelease(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		key, value, ok := strings.Cut(s.Text(), "=")
		if ok {
			values[key] = strings.Trim(value, "\"'")
		}
	}
	return values, s.Err()
}

func Supported(id, version, arch string) bool {
	return id == "debian" && (version == "11" || version == "12" || version == "13") && (arch == "amd64" || arch == "arm64")
}

func ProbeDocker(ctx context.Context, socket string) Docker {
	_, socketErr := os.Stat(socket)
	if os.IsNotExist(socketErr) {
		if _, err := exec.LookPath("docker"); err != nil {
			return Docker{State: "absent", Detail: "Docker n'est pas détecté. Le gestionnaire reste disponible."}
		}
		return Docker{State: "unavailable", Detail: "Client Docker présent, moteur local inaccessible."}
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/version", nil)
	r, err := client.Do(req)
	if err != nil {
		return Docker{State: "unavailable", Detail: "Le moteur Docker local ne répond pas (arrêté, inaccessible ou en panne)."}
	}
	defer r.Body.Close()
	var v struct {
		Version    string
		APIVersion string `json:"ApiVersion"`
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, r.Body, 65536)).Decode(&v) != nil || v.Version == "" || v.APIVersion == "" {
		return Docker{State: "error", Detail: "Réponse du moteur Docker non reconnue."}
	}
	return Docker{State: "available", Version: v.Version, APIVersion: v.APIVersion, Detail: "Moteur local accessible ; sa compatibilité est vérifiée lors de l’installation."}
}

func Inspect(ctx context.Context, stateDir string) Info {
	return (&Inspector{}).Inspect(ctx, stateDir)
}

func (i *Inspector) Inspect(ctx context.Context, stateDir string) Info {
	v, _ := OSRelease("/etc/os-release")
	name, _ := os.Hostname()
	_, systemdErr := os.Stat("/run/systemd/system")
	_, rebootErr := os.Stat("/var/run/reboot-required")
	var stat syscall.Statfs_t
	_ = syscall.Statfs(stateDir, &stat)
	if i.machineType == "" {
		i.machineType, i.machineModel = detectMachine("/")
	}
	resources := i.sample("/proc")
	resources.BatteryPercent = i.batteryPercent("/")
	return Info{Name: name, Distribution: v["PRETTY_NAME"], Release: v["VERSION_ID"], Architecture: runtime.GOARCH,
		MachineType: i.machineType, Model: i.machineModel,
		Supported: Supported(v["ID"], v["VERSION_ID"], runtime.GOARCH), Systemd: systemdErr == nil, FreeBytes: stat.Bavail * uint64(stat.Bsize),
		TotalBytes: stat.Blocks * uint64(stat.Bsize), UsedBytes: (stat.Blocks - stat.Bfree) * uint64(stat.Bsize), StoragePath: stateDir, Resources: resources,
		RebootRequired: rebootErr == nil, Docker: ProbeDocker(ctx, "/var/run/docker.sock"), CheckedAt: time.Now().UTC()}
}
