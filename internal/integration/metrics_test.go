package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/metrics"
)

func TestMetricsHistoryReadsTheSameStoreAsTheWeb(t *testing.T) {
	store := metrics.New(t.TempDir())
	at := time.Now().UTC().Add(-time.Minute)
	battery, receive := 62, 0.0
	const service = "external:redis-1"
	if err := store.Append(metrics.Frame{
		At: at,
		Measurements: []metrics.Measurement{
			{Entity: metrics.Entity{ID: "host", Name: "Hôte", Kind: "host"}, Values: metrics.Values{BatteryPercent: &battery}},
			{Entity: metrics.Entity{ID: service, Name: "redis-1", Kind: "service"}, Values: metrics.Values{CPU: &receive}},
		},
		Network: []metrics.InterfaceMeasurement{{Name: "eth0", TrafficValues: metrics.TrafficValues{Receive: &receive}}},
	}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	options := Options{Authenticate: func(key string) bool { return key == testKey }, Metrics: store}
	handler := New(options)
	const path = "/api/v1/metrics"

	if w := request(handler, "GET", path, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code, w.Body)
	}
	if w := request(handler, "POST", path, "", headers); w.Code != http.StatusMethodNotAllowed {
		t.Fatal(w.Code, w.Body)
	}
	if w := request(handler, "GET", path+"?target="+strings.Repeat("x", metrics.MaxTargetBytes+1), "", headers); w.Code != http.StatusBadRequest {
		t.Fatal(w.Code, w.Body)
	}
	read := func(query string) metrics.History {
		t.Helper()
		w := request(handler, "GET", path+query, "", headers)
		var history metrics.History
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &history) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return history
	}
	host := read("")
	if host.Target != "host" || host.IntervalSeconds != 300 || len(host.Entities) != 2 || len(host.Points) != 1 ||
		!host.Points[0].At.Equal(at) || host.Points[0].BatteryPercent == nil || *host.Points[0].BatteryPercent != battery ||
		host.Points[0].CPU != nil || len(host.Network) != 1 || len(host.Network[0].Points) != 1 {
		t.Fatalf("unexpected host history: %+v", host)
	}
	if point := host.Network[0].Points[0]; point.Receive == nil || *point.Receive != 0 || point.Transmit != nil {
		t.Fatalf("unexpected network sample: %+v", point)
	}
	container := read("?target=" + url.QueryEscape(service))
	if container.Target != service || len(container.Points) != 1 || container.Points[0].CPU == nil ||
		*container.Points[0].CPU != 0 || container.Points[0].BatteryPercent != nil || len(container.Network) != 0 {
		t.Fatalf("unexpected external container history: %+v", container)
	}

	options.Metrics = nil
	w := request(New(options), "GET", path, "", headers)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "metrics_unavailable") {
		t.Fatal(w.Code, w.Body)
	}
}
