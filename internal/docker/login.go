package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

type registryCredentials struct {
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`
	ServerAddress string `json:"serveraddress,omitempty"`
	IdentityToken string `json:"identitytoken,omitempty"`
}

// UseDockerLogin opts in to the service account's default Docker CLI config
// for external images. Only registry requests look up these credentials.
func (c *Client) UseDockerLogin() {
	if home, err := os.UserHomeDir(); err == nil {
		c.dockerConfig = filepath.Join(home, ".docker", "config.json")
	}
}

func (c *Client) withRegistryAuth(ctx context.Context, ref string) (*Client, error) {
	if c.dockerConfig == "" {
		return c, c.registry(ref)
	}
	auth, err := dockerLoginAuth(ctx, c.dockerConfig, ref)
	if err != nil {
		return nil, err
	}
	client := *c
	client.Auth = auth
	return &client, nil
}

func dockerLoginAuth(ctx context.Context, path, ref string) (string, error) {
	server, _, hasPath := strings.Cut(ref, "/")
	if !hasPath || (server != "localhost" && !strings.ContainsAny(server, ".:")) || server == "docker.io" || server == "index.docker.io" {
		server = "https://index.docker.io/v1/"
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("configuration de connexion Docker inaccessible")
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	const maxConfigSize = 1 << 20
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxConfigSize {
		return "", errors.New("configuration de connexion Docker invalide")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConfigSize+1))
	var config struct {
		Auths map[string]struct {
			Auth          string
			IdentityToken string
		}
		CredsStore  string
		CredHelpers map[string]string
	}
	if err != nil || len(data) > maxConfigSize || json.Unmarshal(data, &config) != nil {
		return "", errors.New("configuration de connexion Docker invalide")
	}

	var auth registryCredentials
	helper := config.CredHelpers[server]
	if helper == "" {
		helper = config.CredsStore
	}
	if helper != "" {
		auth, err = dockerCredentialHelper(ctx, helper, server)
		if err != nil {
			return "", err
		}
	} else {
		entry := config.Auths[server]
		auth.IdentityToken = entry.IdentityToken
		if entry.Auth != "" {
			decoded, err := base64.StdEncoding.DecodeString(entry.Auth)
			var ok bool
			auth.Username, auth.Password, ok = strings.Cut(string(decoded), ":")
			if err != nil || !ok || auth.Username == "" {
				return "", errors.New("identifiants Docker invalides pour ce registre")
			}
		}
	}
	if auth.Username == "" && auth.IdentityToken == "" {
		return "", nil
	}
	auth.ServerAddress = server
	encoded, _ := json.Marshal(auth)
	return base64.URLEncoding.EncodeToString(encoded), nil
}

var credentialHelperName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func dockerCredentialHelper(ctx context.Context, helper, server string) (registryCredentials, error) {
	if !credentialHelperName.MatchString(helper) {
		return registryCredentials{}, errors.New("gestionnaire d’identifiants Docker invalide")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker-credential-"+helper, "get")
	cmd.Stdin = strings.NewReader(server)
	cmd.WaitDelay = time.Second
	output := logs.Buffer{ByteLimit: 16 << 10}
	cmd.Stdout = &output
	err := cmd.Run()
	result := output.Snapshot()
	if err != nil {
		if !result.Truncated && strings.TrimSpace(result.Logs) == "credentials not found in native keychain" {
			return registryCredentials{}, nil
		}
		return registryCredentials{}, errors.New("gestionnaire d’identifiants Docker inaccessible")
	}
	var entry struct{ Username, Secret string }
	if result.Truncated || json.Unmarshal([]byte(result.Logs), &entry) != nil || entry.Username == "" || entry.Secret == "" {
		return registryCredentials{}, errors.New("réponse du gestionnaire d’identifiants Docker invalide")
	}
	if entry.Username == "<token>" {
		return registryCredentials{IdentityToken: entry.Secret}, nil
	}
	return registryCredentials{Username: entry.Username, Password: entry.Secret}, nil
}
