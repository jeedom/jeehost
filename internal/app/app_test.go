package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeedom/jeego/internal/config"
)

func TestRunServesAndRejectsSecondInstance(t *testing.T) {
	if os.Getenv("JEEGO_TEST_NO_UNIX") == "1" {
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
	go func() { done <- Run(ctx, p, logger) }()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(8 * time.Second)
	for {
		r, err := client.Get("http://" + c.Address() + "/api/v1/status")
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
	if err := Run(ctx, p, logger); err == nil {
		t.Fatal("second instance started")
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
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	good, err := config.Read(p.Config + ".last-good")
	if err != nil || good != c {
		t.Fatal("working configuration not persisted", good, err)
	}
}
