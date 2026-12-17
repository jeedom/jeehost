package integration

import (
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
)

func TestStorageCleanupRequiresAuthenticationAndConfirmedRevision(t *testing.T) {
	o, _ := fixture(t, nil)
	o.Installation = &deploy.Manager{}
	o.Snapshot = func() Snapshot { return Snapshot{Jeedom: deploy.Report{Enabled: true}} }
	h := New(o)
	path := "/api/v1/management/storage/clean-images"
	if w := request(h, "POST", path, "{}", nil); w.Code != 401 {
		t.Fatal(w.Code, w.Body)
	}
	auth := map[string]string{"Authorization": "Bearer " + testKey}
	for _, input := range []string{
		`{"confirm":false,"revision":"` + strings.Repeat("a", 64) + `"}`,
		`{"confirm":true,"revision":"` + strings.Repeat("z", 64) + `"}`,
		`{"confirm":true,"revision":"` + strings.Repeat("a", 64) + `","images":[]}`,
	} {
		if w := request(h, "POST", path, input, auth); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	o.Snapshot = func() Snapshot { return Snapshot{Observation: true} }
	if w := request(New(o), "POST", path, "{}", auth); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
}
