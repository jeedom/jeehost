package app

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/config"
)

func TestRunServesAndRejectsSecondInstance(t *testing.T) {
	if os.Getenv("JEEHOST_TEST_NO_UNIX") == "1" {
		t.Skip("Unix sockets prohibited by the local execution sandbox; required in GitHub CI")
	}
	t.Setenv("NOTIFY_SOCKET", "")
	t.Setenv("WATCHDOG_USEC", "")
	d, err := os.MkdirTemp("", "jga-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Web.Address = "127.0.0.1"
	c.Web.Port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	apiPort, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.API.Port = apiPort.Addr().(*net.TCPAddr).Port
	apiPort.Close()
	p := Paths{Config: filepath.Join(d, "config.json"), StateDir: filepath.Join(d, "s"), RuntimeDir: filepath.Join(d, "r")}
	if err := config.Save(p.Config, c); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { done <- Run(ctx, p, logger, nil) }()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	deadline := time.Now().Add(8 * time.Second)
	for {
		r, err := client.Get("https://" + c.Address() + "/api/v1/health")
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				break
			}
		}
		select {
		case err := <-done:
			t.Fatal("service exited", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("service not available")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := Run(ctx, p, logger, nil); err == nil {
		t.Fatal("second instance started")
	}
	redirectClient := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer redirectClient.CloseIdleConnections()
	redirect, err := redirectClient.Get("http://" + c.Address() + "/api/v1/status?view=all")
	if err != nil {
		t.Fatal("HTTP connection was not redirected to HTTPS", err)
	}
	redirect.Body.Close()
	if redirect.StatusCode != http.StatusPermanentRedirect || redirect.Header.Get("Location") != "https://"+c.Address()+"/api/v1/status?view=all" || len(redirect.Cookies()) != 0 {
		t.Fatal("invalid HTTP redirect", redirect.Status, redirect.Header)
	}
	privateResponse, err := client.Get("https://" + c.Address() + "/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	privateResponse.Body.Close()
	if privateResponse.StatusCode != http.StatusUnauthorized {
		t.Fatal("web status is public", privateResponse.StatusCode)
	}
	apiResponse, err := client.Get(c.APIURL() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	apiResponse.Body.Close()
	if apiResponse.StatusCode != http.StatusUnauthorized {
		t.Fatal("machine API was not isolated", apiResponse.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(p.StateDir, "api-key.json")); !os.IsNotExist(err) {
		t.Fatal("service startup created a credential", err)
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(p.RuntimeDir, "control.sock"))
	}}
	defer tr.CloseIdleConnections()
	r, err := (&http.Client{Transport: tr, Timeout: time.Second}).Get("http://localhost/api/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	client.CloseIdleConnections()
	tr.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	// Run allows ten seconds for HTTP shutdown. New connections interrupted
	// during startup/probing may take five seconds to become quiescent in net/http.
	case <-time.After(12 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	good, err := config.Read(p.Config + ".last-good")
	if err != nil || good != c {
		t.Fatal("working configuration not persisted", good, err)
	}
}

func TestInvalidHTTPSCertificateDoesNotReplaceLastGoodConfiguration(t *testing.T) {
	root := t.TempDir()
	paths := Paths{Config: filepath.Join(root, "config.json"), StateDir: filepath.Join(root, "state"), RuntimeDir: filepath.Join(root, "run")}
	good := config.Default()
	good.Web.Address = "127.0.0.1"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	good.Web.Port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err = config.Save(paths.Config+".last-good", good); err != nil {
		t.Fatal(err)
	}
	broken := good
	broken.TLS = config.TLS{Certificate: filepath.Join(root, "missing.pem"), Key: filepath.Join(root, "missing.key")}
	if err = config.Save(paths.Config, broken); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err = Run(context.Background(), paths, logger, nil); err == nil {
		t.Fatal("invalid custom certificate accepted")
	}
	saved, err := config.Read(paths.Config + ".last-good")
	if err != nil || saved != good {
		t.Fatal("invalid TLS replaced recovery config", saved, err)
	}
	requested, err := config.Read(paths.Config)
	if err != nil || requested != broken {
		t.Fatal("requested TLS config overwritten", requested, err)
	}
}
