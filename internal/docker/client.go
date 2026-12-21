// Package docker talks only to the local Docker Engine, with API negotiation.
package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrRegistryUnavailable is safe to persist. Daemon messages may contain signed URLs.
var ErrRegistryUnavailable = errors.New("registre d’images injoignable")

var ErrRegistryDNS = fmt.Errorf("%w : résolution DNS impossible", ErrRegistryUnavailable)
var ErrRegistryCertificateNotYetValid = fmt.Errorf("%w : certificat TLS pas encore valide à l’heure de l’hôte", ErrRegistryUnavailable)

func registryConnectionError(message string) error {
	message = strings.ToLower(message)
	if strings.Contains(message, "x509: certificate has expired or is not yet valid: current time ") && strings.Contains(message, " is before ") {
		return ErrRegistryCertificateNotYetValid
	}
	for _, cause := range []string{"no such host", "temporary failure in name resolution", "server misbehaving"} {
		if strings.Contains(message, cause) {
			return ErrRegistryDNS
		}
	}
	for _, cause := range []string{"i/o timeout", "tls handshake timeout", "context deadline exceeded", "client.timeout exceeded", "connection refused", "connection reset by peer", "network is unreachable", "no route to host", "502 bad gateway", "503 service unavailable", "504 gateway timeout"} {
		if strings.Contains(message, cause) {
			return ErrRegistryUnavailable
		}
	}
	return nil
}

var errEngineTimeout = errors.New("délai de réponse du moteur Docker dépassé")

var ErrNotFound = errors.New("ressource Docker introuvable")

type Version struct{ Version, APIVersion, MinAPIVersion, Os, Arch string }
type Platform struct{ OS, Architecture, Variant string }
type Distribution struct {
	Descriptor struct{ Digest, MediaType string }
	Platforms  []Platform
}
type Image struct {
	ID               string `json:"Id"`
	RepoDigests      []string
	Os, Architecture string
	Config           struct {
		Healthcheck struct{ Test []string }
		Volumes     map[string]struct{}
	}
}
type Mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}
type Volume struct {
	Name, Driver    string
	Mountpoint      string
	Labels, Options map[string]string
}
type DeviceMapping struct {
	PathOnHost, PathInContainer, CgroupPermissions string
}
type Healthcheck struct {
	Test []string
}
type HostConfig struct {
	AutoRemove    bool                     `json:",omitempty"`
	CapAdd        []string                 `json:",omitempty"`
	SecurityOpt   []string                 `json:",omitempty"`
	GroupAdd      []string                 `json:",omitempty"`
	Devices       []DeviceMapping          `json:",omitempty"`
	PortBindings  map[string][]PortBinding `json:",omitempty"`
	NetworkMode   string
	Privileged    bool
	Binds         []string
	Mounts        []VolumeMount
	RestartPolicy RestartPolicy
	LogConfig     LogConfig
}
type LogConfig struct {
	Type   string
	Config map[string]string
}

func DefaultLogConfig() LogConfig {
	return LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}}
}

type RestartPolicy struct {
	Name              string
	MaximumRetryCount int
}
type VolumeMount struct {
	Type, Source, Target string
	ReadOnly             bool
	VolumeOptions        *VolumeOptions `json:",omitempty"`
}
type VolumeOptions struct{ NoCopy bool }

type ContainerConfig struct {
	Entrypoint   []string            `json:",omitempty"`
	Healthcheck  *Healthcheck        `json:",omitempty"`
	ExposedPorts map[string]struct{} `json:",omitempty"`
	Tty          bool                `json:",omitempty"`
	Image        string
	User         string   `json:",omitempty"`
	Cmd          []string `json:",omitempty"`
	Env          []string
	Labels       map[string]string
	StopTimeout  int
}
type Container struct {
	ID          string `json:"Id"`
	Name, Image string
	Config      ContainerConfig
	HostConfig  HostConfig
	Mounts      []Mount
	State       struct {
		Running    bool
		Restarting bool
		Paused     bool
		StartedAt  time.Time
		Status     string
		ExitCode   int
		Health     struct{ Status string }
	}
}
type Create struct {
	ContainerConfig
	HostConfig       HostConfig
	NetworkingConfig *NetworkingConfig `json:",omitempty"`
}
type Info struct {
	OSType, Architecture, DockerRootDir string
	SecurityOptions                     []string
}

type Client struct {
	HTTP            *http.Client
	Base, API, Auth string
	StatsHistory    *StatsHistory
	dockerConfig    string
}

func New(socket string) *Client {
	tr := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &Client{HTTP: &http.Client{Transport: tr}, Base: "http://docker", StatsHistory: &StatsHistory{}}
}
func (c *Client) Close() { c.HTTP.CloseIdleConnections() }
func (c *Client) do(ctx context.Context, method, path string, body any, acceptedStatuses ...int) (*http.Response, error) {
	var input io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		input = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.Base+path, input)
	if e != nil {
		return nil, errors.New("requête Docker invalide")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Auth != "" {
		req.Header.Set("X-Registry-Auth", c.Auth)
	}
	response, e := c.HTTP.Do(req)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return nil, errEngineTimeout
		}
		return nil, errors.New("moteur Docker local inaccessible ou délai dépassé")
	}
	if response.StatusCode >= 400 && (strings.HasPrefix(path, c.API+"/distribution/") || strings.HasPrefix(path, c.API+"/images/create?")) {
		var detail struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&detail)
		if err := registryConnectionError(detail.Message); err != nil {
			response.Body.Close()
			return nil, err
		}
		if response.StatusCode == 502 || response.StatusCode == 503 || response.StatusCode == 504 {
			response.Body.Close()
			return nil, ErrRegistryUnavailable
		}
	}
	if response.StatusCode == 404 {
		response.Body.Close()
		return nil, ErrNotFound
	}
	if response.StatusCode >= 300 && !slices.Contains(acceptedStatuses, response.StatusCode) {
		response.Body.Close()
		return nil, fmt.Errorf("opération Docker refusée (HTTP %d) ; consultez le journal du moteur", response.StatusCode)
	}
	return response, nil
}
func (c *Client) json(ctx context.Context, method, path string, body, dest any) error {
	return c.jsonTimeout(ctx, method, path, body, dest, 10*time.Second)
}
func (c *Client) jsonTimeout(ctx context.Context, method, path string, body, dest any, timeout time.Duration, acceptedStatuses ...int) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, e := c.do(ctx, method, path, body, acceptedStatuses...)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if dest == nil {
		_, e = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		return e
	}
	if e = json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(dest); e != nil {
		return errors.New("réponse Docker invalide ou trop volumineuse")
	}
	return nil
}
func apiNumber(v string) (int, error) {
	if !strings.HasPrefix(v, "1.") {
		return 0, errors.New("API Docker non prise en charge")
	}
	return strconv.Atoi(strings.TrimPrefix(v, "1."))
}
func (c *Client) Negotiate(ctx context.Context) (Version, error) {
	var v Version
	if e := c.json(ctx, "GET", "/version", nil, &v); e != nil {
		return v, e
	}
	max, e := apiNumber(v.APIVersion)
	if e != nil {
		return v, e
	}
	min := 0
	if v.MinAPIVersion != "" {
		min, e = apiNumber(v.MinAPIVersion)
		if e != nil {
			return v, e
		}
	}
	if max > 47 {
		max = 47
	}
	if max < 41 || max < min || v.Os != "linux" {
		return v, errors.New("Docker incompatible : moteur Linux avec API 1.41 à 1.47 requise")
	}
	c.API = "/v1." + strconv.Itoa(max)
	return v, nil
}
func (c *Client) Info(ctx context.Context) (Info, error) {
	var d Info
	e := c.json(ctx, "GET", c.API+"/info", nil, &d)
	return d, e
}
func (c *Client) Resolve(ctx context.Context, ref string) (Distribution, error) {
	var d Distribution
	c, e := c.withRegistryAuth(ctx, ref)
	if e != nil {
		return d, e
	}
	e = c.json(ctx, "GET", c.API+"/distribution/"+url.PathEscape(ref)+"/json", nil, &d)
	return d, confirmRegistryTimeout(ctx, ref, e)
}
func (c *Client) InspectImage(ctx context.Context, ref string) (Image, error) {
	var d Image
	e := c.json(ctx, "GET", c.API+"/images/"+url.PathEscape(ref)+"/json", nil, &d)
	return d, e
}
func (c *Client) Pull(ctx context.Context, ref, arch string, report func(string) error) error {
	var progress *pullProgress
	if report != nil {
		progress = newPullProgress(func(message string, _ int) error { return report(message) })
	}
	return c.pull(ctx, ref, arch, progress)
}

// PullInstall adds the overall download and extraction estimate for a missing
// Jeedom image. Registry metadata is optional; Docker can also use a local mirror.
func (c *Client) PullInstall(ctx context.Context, ref, arch string, report func(string, int) error) error {
	progress := newPullProgress(report)
	sizes := make(map[string]int64)
	lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err := c.resolvePlatform(lookup, ref, arch, sizes)
	cancel()
	if err == nil {
		for id, size := range sizes {
			progress.layers[id] = pullLayer{size: size}
		}
	}
	return confirmRegistryTimeout(ctx, ref, c.pull(ctx, ref, arch, progress))
}

func (c *Client) pull(ctx context.Context, ref, arch string, progress *pullProgress) error {
	c, e := c.withRegistryAuth(ctx, ref)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	r, e := c.do(ctx, "POST", c.API+"/images/create?"+url.Values{"fromImage": {ref}, "platform": {"linux/" + arch}}.Encode(), nil)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	// Docker reports registry failures inside an HTTP 200 progress stream.
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<20))
	for {
		var item struct {
			pullEvent
			Error       string
			ErrorDetail struct{ Message string }
		}
		e = dec.Decode(&item)
		if errors.Is(e, io.EOF) {
			return progress.flush(time.Now(), true)
		}
		if e != nil {
			return errors.New("téléchargement Docker interrompu ou réponse invalide")
		}
		if item.Error != "" || item.ErrorDetail.Message != "" {
			for _, message := range []string{item.ErrorDetail.Message, item.Error} {
				if err := registryConnectionError(message); err != nil {
					return err
				}
			}
			return errors.New("téléchargement de l'image refusé ; vérifiez le registre et l'espace disque")
		}
		progress.update(item.pullEvent)
		if e = progress.flush(time.Now(), false); e != nil {
			return e
		}
	}
}
func (c *Client) Container(ctx context.Context, name string) (Container, error) {
	var d Container
	e := c.json(ctx, "GET", c.API+"/containers/"+url.PathEscape(name)+"/json", nil, &d)
	return d, e
}
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	// The list endpoint has a string State; inspect returns a State object.
	// Decode only the identity and mounts needed to detect shared storage.
	var summaries []struct {
		ID      string `json:"Id"`
		ImageID string `json:"ImageID"`
		Image   string
		Names   []string
		Labels  map[string]string
		State   string
		Mounts  []Mount
	}
	e := c.json(ctx, "GET", c.API+"/containers/json?all=true", nil, &summaries)
	if e != nil {
		return nil, e
	}
	result := make([]Container, 0, len(summaries))
	for _, s := range summaries {
		c := Container{ID: s.ID, Image: s.ImageID, Mounts: s.Mounts}
		if len(s.Names) > 0 {
			c.Name = s.Names[0]
		}
		c.Config.Image, c.Config.Labels = s.Image, s.Labels
		c.State.Status = s.State
		c.State.Running, c.State.Paused, c.State.Restarting = s.State == "running", s.State == "paused", s.State == "restarting"
		result = append(result, c)
	}
	return result, nil
}
func (c *Client) Volume(ctx context.Context, name string) (Volume, error) {
	var d Volume
	e := c.json(ctx, "GET", c.API+"/volumes/"+url.PathEscape(name), nil, &d)
	return d, e
}
func (c *Client) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	return c.json(ctx, "POST", c.API+"/volumes/create", Volume{Name: name, Driver: "local", Labels: labels}, nil)
}

// Deletion is reserved for a durably confirmed reset. Never force a busy volume.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.jsonTimeout(ctx, "DELETE", c.API+"/volumes/"+url.PathEscape(name)+"?force=false", nil, nil, 90*time.Second)
}
func (c *Client) CreateContainer(ctx context.Context, name string, spec Create) (string, error) {
	var d struct {
		ID string `json:"Id"`
	}
	e := c.jsonTimeout(ctx, "POST", c.API+"/containers/create?"+url.Values{"name": {name}}.Encode(), spec, &d, 5*time.Minute)
	return d.ID, e
}
func (c *Client) Start(ctx context.Context, id string) error {
	// Docker returns 304 when the container is already in the requested state.
	return c.jsonTimeout(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/start", nil, nil, 90*time.Second, http.StatusNotModified)
}

func (c *Client) Stop(ctx context.Context, id string) error {
	return c.jsonTimeout(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/stop?t=90", nil, nil, 100*time.Second, http.StatusNotModified)
}

// Never force removal, and never request removal of volumes.
func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	return c.jsonTimeout(ctx, "DELETE", c.API+"/containers/"+url.PathEscape(id)+"?force=false&v=false", nil, nil, 90*time.Second)
}
func (c *Client) Restart(ctx context.Context, id string) error {
	return c.jsonTimeout(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/restart?t=90", nil, nil, 180*time.Second)
}
func (c *Client) SetRestartPolicy(ctx context.Context, id string, policy RestartPolicy) error {
	return c.json(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/update", struct{ RestartPolicy RestartPolicy }{policy}, nil)
}

func (c *Client) registry(ref string) error {
	if c.Auth == "" {
		return nil
	}
	b, e := base64.URLEncoding.DecodeString(c.Auth)
	var auth struct {
		Server string `json:"serveraddress"`
	}
	if e != nil || json.Unmarshal(b, &auth) != nil || auth.Server != strings.Split(ref, "/")[0] {
		return errors.New("les identifiants configurés ne correspondent pas au registre de cette image")
	}
	return nil
}
