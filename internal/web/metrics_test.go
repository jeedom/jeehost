package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/auth"
	"github.com/jeedom/jeehost/internal/metrics"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestMetricsPrivateReadAndTarget(t *testing.T) {
	sessions, err := auth.New(&passwordBackend{password: "root-password"}, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	store := metrics.New(t.TempDir())
	cpu := 22.0
	rx, tx := 125000.0, 250000.0
	if err := store.Append(metrics.Frame{At: time.Now(), Network: []metrics.InterfaceMeasurement{{Name: "eth0", TrafficValues: metrics.TrafficValues{Receive: &rx, Transmit: &tx}}}, Measurements: []metrics.Measurement{{Entity: metrics.Entity{ID: "service:lns", Name: "LNS", Kind: "service"}, Values: metrics.Values{CPU: &cpu}}}}); err != nil {
		t.Fatal(err)
	}
	visits := 0
	h, err := New(Options{Auth: sessions, Metrics: store, Tasks: tasks.New(t.TempDir(), t.TempDir()), Snapshot: func() Status { return Status{} }, ViewActivity: func() { visits++ }})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := sessions.Login(context.Background(), "root-password", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, authenticated := range []bool{false, true} {
		r := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/metrics?target=service:lns", nil)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if !authenticated {
			if w.Code != 401 {
				t.Fatal("history leaked", w.Code)
			}
			continue
		}
		var result metrics.History
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Target != "service:lns" || len(result.Points) != 1 || result.Points[0].CPU == nil || *result.Points[0].CPU != 22 {
			t.Fatal(w.Code, w.Body)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("private history must not be cached")
		}
	}
	r := httptest.NewRequest("GET", "https://127.0.0.1:81/api/v1/metrics?target=host", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var history metrics.History
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &history) != nil || len(history.Network) != 1 || history.Network[0].Points[0].Receive == nil || *history.Network[0].Points[0].Receive != rx || *history.Network[0].Points[0].Transmit != tx {
		t.Fatal(w.Code, w.Body)
	}
	if visits != 0 {
		t.Fatal("history must not renew the shared collector lease")
	}
}
