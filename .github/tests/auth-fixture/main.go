// Test-only loopback fixture: real HTTPS/session/PTY code, fake PAM credentials.
// This executable is never included in the Jeego release archives.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/jeedom/jeego/internal/auth"
	"github.com/jeedom/jeego/internal/config"
	"github.com/jeedom/jeego/internal/console"
	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/tasks"
	"github.com/jeedom/jeego/internal/web"
	"github.com/jeedom/jeego/internal/webtls"
)

type backend struct {
	mu       sync.Mutex
	password string
}

func (b *backend) Authenticate(_ context.Context, p string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p != b.password {
		return auth.ErrCredentials
	}
	return nil
}
func (b *backend) ChangePassword(_ context.Context, p, n string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p != b.password {
		return auth.ErrCredentials
	}
	b.password = n
	return nil
}
func main() {
	dir, err := os.MkdirTemp("", "jeego-auth-ui-")
	must(err)
	defer os.RemoveAll(dir)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	provider, err := webtls.Open(filepath.Join(dir, "tls"), "", "", "fixture")
	must(err)
	sessions, err := auth.New(&backend{password: "fixture-root-password"}, filepath.Join(dir, "sessions.json"), "fixture", nil)
	must(err)
	defer sessions.Close()
	hub := console.New()
	hub.Command = func() *exec.Cmd {
		cmd := exec.Command("/bin/bash", "--noprofile", "--norc", "-i")
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "TERM=xterm-256color", "LANG=C.UTF-8", "PATH=/usr/bin:/bin", "PS1=fixture$ "}
		return cmd
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	handler, err := web.New(web.Options{Auth: sessions, Console: hub, TLS: provider, Context: ctx, Tasks: tasks.New(filepath.Join(dir, "state"), filepath.Join(dir, "run")), Snapshot: func() web.Status {
		return web.Status{Config: config.Default(), Version: "test-auth", StartedAt: time.Now(), Host: host.Info{Name: "Jeego test", Distribution: "Debian 13", Architecture: "amd64"}}
	}})
	must(err)
	server := &http.Server{Handler: handler, TLSConfig: provider.Config(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); server.Close() }()
	data, _ := json.Marshal(map[string]string{"url": "https://" + listener.Addr().String(), "ca": filepath.Join(dir, "tls", "identity.json")})
	fmt.Println(string(data))
	if err = server.ServeTLS(listener, "", ""); err != nil && err != http.ErrServerClosed {
		panic(err)
	}
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
