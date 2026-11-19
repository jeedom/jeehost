package update

import "testing"

func TestWorkerActive(t *testing.T) {
	for status, want := range map[string]bool{"starting": true, "running": true, "succeeded": false, "failed": false} {
		if got := (WebStatus{Worker: &WorkerRequest{Status: status}}).WorkerActive(); got != want {
			t.Fatal(status, got)
		}
	}
	if (WebStatus{}).WorkerActive() {
		t.Fatal("no worker reported active")
	}
}
