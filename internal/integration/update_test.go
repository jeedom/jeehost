package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeedom/jeehost/internal/update"
)

type fakeSelfUpdater struct {
	status  update.WebStatus
	checks  int
	version string
	channel update.Channel
}

func (u *fakeSelfUpdater) Status() update.WebStatus { return u.status }

func (u *fakeSelfUpdater) Check(_ context.Context, channel update.Channel) error {
	u.checks++
	u.channel = channel
	return nil
}

func (u *fakeSelfUpdater) Start(_ context.Context, version string, channel update.Channel) (update.WorkerRequest, error) {
	u.version = version
	u.channel = channel
	return update.WorkerRequest{Version: version, Status: "starting"}, nil
}

func TestMachineSelfUpdateUsesConfiguredChannel(t *testing.T) {
	options, _ := fixture(t, nil)
	updater := &fakeSelfUpdater{status: update.WebStatus{
		Enabled: true, State: "available", Channel: update.Beta, Result: update.Result{Latest: "0.31.5"},
	}}
	options.Updates = updater
	handler := New(options)
	headers := map[string]string{"Authorization": "Bearer " + testKey}
	status := request(handler, "GET", "/api/v1/update/status", "", headers)
	var data struct {
		Version string
		Latest  string
	}
	if status.Code != 200 || json.Unmarshal(status.Body.Bytes(), &data) != nil || data.Version != "test" || data.Latest != "0.31.5" {
		t.Fatalf("unexpected update status: %d %s", status.Code, status.Body)
	}
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/update/check", `{"channel":"stable"}`, 400},
		{"/update", `{"version":"0.31.5","channel":"stable"}`, 400},
		{"/update", `{}`, 400},
		{"/update/check", `{}`, 202},
		{"/update", `{"version":"0.31.5"}`, 202},
	} {
		response := request(handler, "POST", "/api/v1"+tc.path, tc.body, headers)
		if response.Code != tc.status {
			t.Fatalf("%s: got %d, want %d: %s", tc.path, response.Code, tc.status, response.Body)
		}
	}
	if updater.checks != 1 || updater.channel != "" || updater.version != "0.31.5" {
		t.Fatalf("unexpected updater calls: %+v", updater)
	}
	response := request(handler, "POST", "/api/v1/update", `{"version":"0.31.5"}`, nil)
	if response.Code != 401 {
		t.Fatalf("installation without bearer: %d %s", response.Code, response.Body)
	}
	options.Snapshot = func() Snapshot { return Snapshot{Observation: true} }
	response = request(New(options), "POST", "/api/v1/update/check", `{}`, headers)
	if response.Code != 409 || updater.checks != 1 {
		t.Fatalf("check in observation mode: %d %s", response.Code, response.Body)
	}
}
