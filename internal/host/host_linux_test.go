package host

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestDockerObservation(t *testing.T) {
	if os.Getenv("JEEHOST_TEST_NO_UNIX") == "1" {
		t.Skip("Unix sockets prohibited by the local execution sandbox; required in GitHub CI")
	}
	d, err := os.MkdirTemp("", "jgh-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	p := filepath.Join(d, "docker.sock")
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/version" {
			t.Errorf("unexpected Docker request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"Version":"test-engine","ApiVersion":"1.50"}`))
	})}
	go s.Serve(l)
	defer s.Close()
	info := ProbeDocker(context.Background(), p)
	if info.State != "available" || info.Version != "test-engine" {
		t.Fatal(info)
	}
	s.Close()
	if info = ProbeDocker(context.Background(), p); info.State == "available" {
		t.Fatal("stopped daemon reported available")
	}
	for _, v := range []string{"11", "12", "13"} {
		for _, arch := range []string{"amd64", "arm64"} {
			if !Supported("debian", v, arch) {
				t.Fatal(v, arch)
			}
		}
	}
	if Supported("ubuntu", "13", "amd64") || Supported("debian", "10", "amd64") || Supported("debian", "13", "arm") {
		t.Fatal("unsupported platform accepted")
	}
}
