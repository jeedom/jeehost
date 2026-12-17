package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeedom/jeehost/internal/host"
	"github.com/jeedom/jeehost/internal/logs"
)

func TestLogRoutesValidateSourceAndPreserveWebGuards(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	calls := 0
	c := &host.Controller{Root: root, LogRun: func(context.Context, ...string) (logs.Snapshot, error) {
		calls++
		return logs.Snapshot{Logs: "<script>message</script>", Truncated: true}, nil
	}}
	handler, err := newTestHandler(t, Options{Host: c})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source, host, site string
		code               int
	}{
		{"system", "localhost", "", 200}, {"network", "localhost", "", 200}, {"jeehost", "localhost", "", 200}, {"docker", "localhost", "", 200}, {"kernel", "localhost", "", 200},
		{"../../etc/shadow", "localhost", "", 400}, {"", "localhost", "", 400},
		{"jeedom", "localhost", "", 409}, {"mosquitto", "localhost", "", 400},
		{"system", "attacker.invalid", "", 403}, {"system", "localhost", "cross-site", 403},
	} {
		r := httptest.NewRequest("GET", "http://localhost/api/v1/logs?source="+tc.source, nil)
		r.Host = tc.host
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body)
		}
		if w.Code == 200 {
			var body logs.Snapshot
			if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Logs != "<script>message</script>" || !body.Truncated {
				t.Fatal(body, err)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("logs could be cached")
			}
		}
	}
	if calls != 5 {
		t.Fatal("rejected request invoked reader", calls)
	}
}

func TestLogReadConcurrencyIsBoundedAndDoesNotBlockHealth(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0700)
	started, release := make(chan struct{}, 4), make(chan struct{})
	defer close(release)
	c := &host.Controller{Root: root, LogRun: func(ctx context.Context, _ ...string) (logs.Snapshot, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return logs.Snapshot{}, nil
	}}
	h, err := newTestHandler(t, Options{Host: c})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		go func() {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://localhost/api/v1/logs?source=system", nil))
		}()
	}
	for i := 0; i < 4; i++ {
		<-started
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/logs?source=system", nil))
	if w.Code != 429 {
		t.Fatal("too many concurrent readers accepted", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/health", nil))
	if w.Code != 200 {
		t.Fatal("log reads blocked health")
	}
}
