package deploy

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jeedom/jeego/internal/docker"
)

//go:embed services/*.json
var serviceFiles embed.FS

const ServiceCatalogDir = "/etc/jeego/services.d"

var serviceKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var serviceVariable = regexp.MustCompile(`\{\{([a-z][a-z0-9-]{0,31})\}\}`)
var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ServiceManifest describes a local service or a validated plugin service.
type ServiceManifest struct {
	SchemaVersion int                `json:"schema_version"`
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Description   string             `json:"description,omitempty"`
	SetupHint     string             `json:"setup_hint,omitempty"`
	Integration   string             `json:"integration,omitempty"`
	Owner         string             `json:"owner,omitempty"`
	JeedomConfig  string             `json:"jeedom_config,omitempty"`
	Parameters    []ServiceParameter `json:"parameters,omitempty"`
	Containers    []ServiceContainer `json:"containers"`
}
type ServiceParameter struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // string, secret, integer, boolean, port
	Default  string   `json:"default"`
	Required bool     `json:"required,omitempty"`
	Hidden   bool     `json:"hidden,omitempty"`
	Min      *int     `json:"min,omitempty"`
	Max      *int     `json:"max,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Pattern  string   `json:"pattern,omitempty"`
}
type ServiceWeb struct {
	Port   int    `json:"port"`
	Scheme string `json:"scheme,omitempty"`
	Path   string `json:"path,omitempty"`
}
type ServiceContainer struct {
	Entrypoint         []string               `json:"entrypoint,omitempty"`
	Capabilities       []string               `json:"capabilities,omitempty"`
	Devices            []docker.DeviceMapping `json:"devices,omitempty"`
	DisableHealthcheck bool                   `json:"disable_healthcheck,omitempty"`
	Web                *ServiceWeb            `json:"web,omitempty"`
	ID                 string                 `json:"id"`
	Image              string                 `json:"image"`
	User               string                 `json:"user,omitempty"`
	Command            []string               `json:"command,omitempty"`
	Environment        map[string]string      `json:"environment,omitempty"`
	Network            string                 `json:"network,omitempty"`        // bridge (private network) or host
	RestartPolicy      string                 `json:"restart_policy,omitempty"` // default unless-stopped; explicit alternatives remain available to local manifests
	DependsOn          []string               `json:"depends_on,omitempty"`
	Ports              []ServicePort          `json:"ports,omitempty"`
	LocalPorts         []ServicePort          `json:"local_ports,omitempty"`
	Mounts             []ServiceMount         `json:"mounts,omitempty"`
}
type ServicePort struct {
	Container int    `json:"container"`
	Host      string `json:"host"`
	Address   string `json:"address,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
}
type ServiceMount struct {
	Type          string `json:"type"` // volume, bind, tmpfs
	Source        string `json:"source,omitempty"`
	Target        string `json:"target"`
	ReadOnly      bool   `json:"read_only,omitempty"`
	WhenParameter string `json:"when_parameter,omitempty"`
}

func (m ServiceMount) enabled(values map[string]string) bool {
	return m.WhenParameter == "" || values[m.WhenParameter] != ""
}

func decodeService(data []byte) (ServiceManifest, error) {
	d, err := parseService(data)
	if err != nil {
		return d, err
	}
	return d, d.Validate()
}

func parseService(data []byte) (ServiceManifest, error) {
	var d ServiceManifest
	if len(data) > 64<<10 {
		return d, errors.New("description de service limitée à 64 Kio")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) {
		return d, errors.New("contenu JSON supplémentaire")
	}
	return d, nil
}
func loadServiceManifests(dir string) ([]ServiceManifest, error) {
	builtins, err := builtinServiceManifests()
	if err != nil {
		return nil, err
	}
	// Embedded definitions never change. Callers still own independent copies;
	// local files below are deliberately reloaded and revalidated on every call.
	result := make([]ServiceManifest, len(builtins))
	for i, d := range builtins {
		result[i] = cloneServiceManifest(d)
	}
	if dir == "" {
		return result, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, d := range result {
		seen[d.ID] = true
	}
	count := 0
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		count++
		if count > 64 {
			return result, errors.New("catalogue limité à 64 fichiers locaux")
		}
		path := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
			return result, fmt.Errorf("description %s non régulière ou trop volumineuse", entry.Name())
		}
		f, err := os.Open(path)
		if err != nil {
			return result, err
		}
		b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
		f.Close()
		if err != nil {
			return result, err
		}
		d, err := decodeService(b)
		if err != nil {
			return result, fmt.Errorf("description %s : %w", entry.Name(), err)
		}
		if seen[d.ID] || d.ID == "mosquitto" || d.ID == frpServiceID || d.Owner != "" || d.Integration != "" || d.JeedomConfig != "" || d.hasSerialDevice() {
			return result, fmt.Errorf("identifiant réservé, dupliqué ou intégration privée : %s", d.ID)
		}
		seen[d.ID] = true
		result = append(result, d)
	}
	return result, nil
}
func (d ServiceManifest) Validate() error {
	bad := func() error { return fmt.Errorf("description du service %q invalide", d.ID) }
	if d.SchemaVersion != 1 || !serviceKey.MatchString(d.ID) || (d.ID == "jeedom" || d.ID == "catalog-error") || d.Name == "" || len(d.Name) > 80 || len(d.Description) > 1000 || len(d.SetupHint) > 1000 || len(d.Containers) < 1 || len(d.Containers) > 16 || len(d.Parameters) > 32 {
		return bad()
	}
	if d.Integration != "" && (d.ID != "mosquitto" || d.Integration != "mqtt2" || len(d.Containers) != 1 || len(d.Parameters) != 0) {
		return bad()
	}
	if d.Owner != "" {
		if err := d.validateDeclaredService(); err != nil {
			return err
		}
	}
	if d.JeedomConfig != "" && (d.Integration != "" || !jeedomServiceConfig.MatchString(d.JeedomConfig)) {
		return bad()
	}
	hasJeedomMount := false
	seenParams := map[string]bool{}
	for _, p := range d.Parameters {
		if !serviceKey.MatchString(p.ID) || seenParams[p.ID] || p.Label == "" || len(p.Label) > 100 || !slices.Contains([]string{"string", "secret", "integer", "boolean", "port"}, p.Type) || len(p.Choices) > 100 {
			return bad()
		}
		if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
			return bad()
		}
		if p.Hidden && p.Required && p.Default == "" {
			return bad()
		}

		if p.Type == "secret" && (p.Default != "" || len(p.Choices) > 0) {
			return bad()
		}
		if p.Pattern != "" {
			if len(p.Pattern) > 256 || (p.Type != "string" && p.Type != "secret") {
				return bad()
			}
			if _, err := regexp.Compile("^(?:" + p.Pattern + ")$"); err != nil {
				return bad()
			}
		}
		seenParams[p.ID] = true
	}
	values, err := d.values(nil, true)
	if err != nil {
		return err
	}
	check := func(value string) bool {
		if len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
			return false
		}
		for _, match := range serviceVariable.FindAllStringSubmatch(value, -1) {
			if !seenParams[match[1]] {
				return false
			}
		}
		rest := serviceVariable.ReplaceAllString(value, "")
		return !strings.Contains(rest, "{{") && !strings.Contains(rest, "}}")
	}
	seenContainers := map[string]bool{}
	for _, c := range d.Containers {
		if !serviceKey.MatchString(c.ID) || seenContainers[c.ID] || !referencePattern.MatchString(c.Image) || strings.Contains(c.Image, "..") || len(c.Image) > 512 || !slices.Contains([]string{"", "bridge", "host"}, c.Network) || len(c.Ports) > 64 || len(c.LocalPorts) > 64 || len(c.Mounts) > 64 || len(c.Environment) > 128 || len(c.Command) > 128 || !check(c.User) {
			return bad()
		}

		if len(c.Entrypoint) > 128 || len(c.Capabilities) > 2 || len(c.Devices) > 1 {
			return bad()
		}
		if !slices.Contains([]string{"", "no", "on-failure", "unless-stopped"}, c.RestartPolicy) {
			return bad()
		}
		for _, capability := range c.Capabilities {
			if !slices.Contains([]string{"NET_ADMIN", "SYS_ADMIN"}, capability) {
				return bad()
			}
		}
		for _, device := range c.Devices {
			if seenParams[serialDeviceParameter] && isSerialDeviceTemplate(device) {
				continue
			}
			if device.PathOnHost != "/dev/net/tun" || device.PathInContainer != "/dev/net/tun" || device.CgroupPermissions != "rwm" {
				return bad()
			}
		}
		if c.Web != nil && (c.Web.Port < 1 || c.Web.Port > 65535 || !slices.Contains([]string{"", "http", "https"}, c.Web.Scheme) || (c.Web.Path != "" && (!strings.HasPrefix(c.Web.Path, "/") || strings.HasPrefix(c.Web.Path, "//"))) || strings.ContainsAny(c.Web.Path, "\x00\r\n\\") || len(c.Web.Path) > 1024) {
			return bad()
		}
		for _, value := range c.Entrypoint {
			if !check(value) {
				return bad()
			}
		}
		for _, dep := range c.DependsOn {
			if !seenContainers[dep] {
				return fmt.Errorf("%s : dépendance %s à déclarer avant %s", d.ID, dep, c.ID)
			}
		}
		seenContainers[c.ID] = true
		for _, v := range c.Command {
			if !check(v) {
				return bad()
			}
		}
		for k, v := range c.Environment {
			if !envKey.MatchString(k) || !check(v) {
				return bad()
			}
		}
		targets := map[string]bool{}
		for _, mount := range c.Mounts {
			if !filepath.IsAbs(mount.Target) || filepath.Clean(mount.Target) != mount.Target || mount.Target == "/" || targets[mount.Target] || strings.ContainsAny(mount.Target, "\x00\r\n") {
				return bad()
			}
			targets[mount.Target] = true
			if mount.WhenParameter != "" && (mount.Type != "bind" || !mount.ReadOnly ||
				strings.HasPrefix(mount.Source, "jeedom:") ||
				!slices.ContainsFunc(d.Parameters, func(p ServiceParameter) bool {
					return p.ID == mount.WhenParameter && p.Type == "string" && !p.Required
				})) {
				return bad()
			}
			switch mount.Type {
			case "volume":
				if !serviceKey.MatchString(mount.Source) {
					return bad()
				}
			case "bind":
				if strings.HasPrefix(mount.Source, "jeedom:") {
					if d.JeedomConfig != "" && mount.Source == "jeedom:"+filepath.Dir(d.JeedomConfig) {
						hasJeedomMount = true
						break
					}
					if d.Owner != "" && d.pluginMount(mount) {
						break
					}
					if d.JeedomConfig == "plugins/zwavejs/data/store/settings.json" && mount.ReadOnly && mount.Source == "jeedom:plugins/zwavejs/core/config/config" {
						break
					}
					if d.Integration != "mqtt2" || !mount.ReadOnly || !slices.Contains([]string{"jeedom:plugins/mqtt2/data", "jeedom:plugins/mqtt2/core/config"}, mount.Source) {
						return bad()
					}
				} else if !filepath.IsAbs(mount.Source) || filepath.Clean(mount.Source) != mount.Source || strings.ContainsAny(mount.Source, "\x00\r\n") {
					return bad()
				}
			case "tmpfs":
				if mount.Source != "" {
					return bad()
				}
			default:
				return bad()
			}
		}
		for _, p := range c.Ports {
			if c.Network == "host" || p.Container < 1 || p.Container > 65535 || !check(p.Host) || !slices.Contains([]string{"", "tcp", "udp"}, p.Protocol) || (p.Address != "" && net.ParseIP(p.Address) == nil) {
				return bad()
			}
			// A configurable published port must refer to a typed port parameter.
			if strings.Contains(p.Host, "{{") {
				match := serviceVariable.FindStringSubmatch(p.Host)
				if len(match) != 2 || match[0] != p.Host {
					return bad()
				}
				found := false
				for _, parameter := range d.Parameters {
					if parameter.ID == match[1] && parameter.Type == "port" {
						found = true
					}
				}
				if !found {
					return bad()
				}
			}
			n, err := strconv.Atoi(expandService(p.Host, values))
			if err != nil || n < 1 || n > 65535 {
				return bad()
			}
		}
		for _, p := range c.LocalPorts {
			if c.Network == "host" || validateServiceBinding(p) != nil || (p.Address != "" && p.Address != "127.0.0.1") || (p.Protocol != "" && p.Protocol != "tcp") {
				return bad()
			}
		}
	}
	if d.JeedomConfig != "" && !hasJeedomMount {
		return bad()
	}
	return d.validatePorts(values)
}
func (d ServiceManifest) Values(input map[string]string) (map[string]string, error) {
	return d.values(input, false)
}

// Partial validation permits absent required strings while checking manifests or
// requests. The complete merged values are always checked under the task lock.
func (d ServiceManifest) values(input map[string]string, partial bool) (map[string]string, error) {
	result := map[string]string{}
	known := map[string]bool{}
	for _, p := range d.Parameters {
		known[p.ID] = true
		v := p.Default
		if chosen, ok := input[p.ID]; ok {
			v = chosen
		}
		_, supplied := input[p.ID]
		if partial && !supplied && v == "" && (p.Type == "string" || p.Type == "secret") {
			result[p.ID] = v
			continue
		}
		invalid := len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") || strings.Contains(v, "{{") || strings.Contains(v, "}}") || (p.Required && v == "")
		switch p.Type {
		case "port", "integer":
			n, err := strconv.Atoi(v)
			invalid = invalid || err != nil || (p.Type == "port" && (n < 1 || n > 65535)) || (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max)
			if err == nil {
				v = strconv.Itoa(n)
			}
		case "boolean":
			invalid = invalid || (v != "true" && v != "false")
		}
		if p.Pattern != "" && v != "" {
			matched, err := regexp.MatchString("^(?:"+p.Pattern+")$", v)
			invalid = invalid || err != nil || !matched
		}
		if p.ID == serialDeviceParameter && v != "" && d.hasSerialDevice() && !validSerialDevicePath(v) {
			invalid = true
		}
		if len(p.Choices) > 0 && !slices.Contains(p.Choices, v) {
			invalid = true
		}
		if invalid {
			return nil, fmt.Errorf("paramètre %s invalide", p.ID)
		}
		result[p.ID] = v
	}
	for k := range input {
		if !known[k] {
			return nil, fmt.Errorf("paramètre inconnu : %s", k)
		}
	}
	if err := d.validatePorts(result); err != nil {
		return nil, err
	}
	return result, nil
}
func (d ServiceManifest) validatePorts(values map[string]string) error {
	type binding struct {
		address, protocol string
		port              int
	}
	var used []binding
	for _, c := range d.Containers {
		for _, p := range resolvedServicePorts(c, values) {
			n, err := strconv.Atoi(expandService(p.Host, values))
			if err != nil || n < 1 || n > 65535 {
				return errors.New("port publié invalide")
			}
			protocol := p.Protocol
			if protocol == "" {
				protocol = "tcp"
			}
			address := p.Address
			if address == "" {
				address = "127.0.0.1"
			}
			for _, b := range used {
				if b.port == n && b.protocol == protocol && serviceAddressesOverlap(b.address, address) {
					return errors.New("ports publiés en conflit dans le service")
				}
			}
			used = append(used, binding{address, protocol, n})
		}
	}
	return nil
}
func expandService(value string, values map[string]string) string {
	if !strings.Contains(value, "{{") {
		return value
	}
	return serviceVariable.ReplaceAllStringFunc(value, func(match string) string { return values[match[2:len(match)-2]] })
}
func serviceName(d ServiceManifest, c ServiceContainer) string {
	if d.Integration == "mqtt2" {
		return MosquittoName
	}
	return "jeego-" + d.ID + "-" + c.ID
}
func serviceVolume(d ServiceManifest, key string) string { return "jeego-" + d.ID + "-" + key }
func serviceNetwork(d ServiceManifest) string            { return "jeego-" + d.ID }
func serviceRole(d ServiceManifest, c ServiceContainer) string {
	if d.Integration == "mqtt2" {
		return "mosquitto"
	}
	return "service-" + d.ID + "-" + c.ID
}
func serviceVolumeRole(d ServiceManifest, key string) string { return d.ID + "-" + key }
func serviceSpec(d ServiceManifest, c ServiceContainer, id, pinned, configRoot string, values map[string]string) docker.Create {
	var spec docker.Create
	spec.Image = pinned
	spec.User = expandService(c.User, values)
	for _, value := range c.Entrypoint {
		spec.Entrypoint = append(spec.Entrypoint, expandService(value, values))
	}
	if c.DisableHealthcheck {
		spec.Healthcheck = &docker.Healthcheck{Test: []string{"NONE"}}
	}
	spec.HostConfig.CapAdd = slices.Clone(c.Capabilities)
	for _, device := range c.Devices {
		if isSerialDeviceTemplate(device) {
			device.PathOnHost = values[serialDeviceParameter]
			if device.PathOnHost == "" {
				continue
			}
		}
		spec.HostConfig.Devices = append(spec.HostConfig.Devices, device)
	}
	spec.Labels = labels(id, serviceRole(d, c))
	spec.StopTimeout = 30
	for _, value := range c.Command {
		spec.Cmd = append(spec.Cmd, expandService(value, values))
	}
	keys := make([]string, 0, len(c.Environment))
	for k := range c.Environment {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		spec.Env = append(spec.Env, k+"="+expandService(c.Environment[k], values))
	}
	spec.HostConfig.NetworkMode = c.Network
	if c.Network == "" || c.Network == "bridge" {
		spec.HostConfig.NetworkMode = serviceNetwork(d)
		spec.NetworkingConfig = &docker.NetworkingConfig{EndpointsConfig: map[string]docker.EndpointSettings{serviceNetwork(d): {Aliases: []string{c.ID}}}}
	}
	spec.HostConfig.RestartPolicy = docker.RestartPolicy{Name: "unless-stopped"}
	if c.RestartPolicy != "" {
		spec.HostConfig.RestartPolicy.Name = c.RestartPolicy
	}
	spec.HostConfig.LogConfig.Type = "json-file"
	spec.HostConfig.LogConfig.Config = map[string]string{"max-size": "10m", "max-file": "3"}
	for _, p := range resolvedServicePorts(c, values) {
		protocol := p.Protocol
		if protocol == "" {
			protocol = "tcp"
		}
		key := strconv.Itoa(p.Container) + "/" + protocol
		address := p.Address
		if address == "" {
			address = "127.0.0.1"
		}
		if spec.ExposedPorts == nil {
			spec.ExposedPorts = map[string]struct{}{}
			spec.HostConfig.PortBindings = map[string][]docker.PortBinding{}
		}
		spec.ExposedPorts[key] = struct{}{}
		spec.HostConfig.PortBindings[key] = append(spec.HostConfig.PortBindings[key], docker.PortBinding{HostIP: address, HostPort: expandService(p.Host, values)})
	}
	for _, mount := range c.Mounts {
		if !mount.enabled(values) {
			continue
		}
		source := mount.Source
		if mount.Type == "volume" {
			source = serviceVolume(d, source)
		} else if strings.HasPrefix(source, "jeedom:") {
			source = filepath.Join(configRoot, strings.TrimPrefix(source, "jeedom:"))
		}
		if d.Owner != "" && mount.Type == "bind" && mount.Source == "/run/dbus" {
			spec.HostConfig.SecurityOpt = []string{"no-new-privileges"}
		}
		m := docker.VolumeMount{Type: mount.Type, Source: source, Target: mount.Target, ReadOnly: mount.ReadOnly}
		// Image-declared volumes keep Docker's default initial data copy.
		if mount.Type == "volume" && mount.Source != serviceImageVolumeKey(c.ID, mount.Target) {
			m.VolumeOptions = &docker.VolumeOptions{NoCopy: true}
		}
		spec.HostConfig.Mounts = append(spec.HostConfig.Mounts, m)
	}
	return spec
}
