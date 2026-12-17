package docker

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestStorageAPIAndNonForcedImageDeletion(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			if r.Method != "GET" || r.URL.Path != "/system/df" {
				t.Error(r.Method, r.URL)
			}
			w.Write([]byte(`{"LayersSize":100,"Images":[{"Id":"sha256:abc","Size":100,"SharedSize":20,"Containers":0}],"Volumes":[{"Name":"data","Labels":{"io.jeehost.instance":"owned"},"UsageData":{"Size":42,"RefCount":1}}]}`))
		} else {
			if r.Method != "DELETE" || r.URL.Path != "/images/"+id || r.URL.Query().Get("force") != "false" || r.URL.Query().Get("noprune") != "true" {
				t.Error("unsafe deletion", r.Method, r.URL)
			}
			w.Write([]byte(`[]`))
		}
	})
	u, err := c.DiskUsage(context.Background())
	if err != nil || u.LayersSize != 100 || u.Volumes[0].UsageData.Size != 42 || u.Volumes[0].Labels["io.jeehost.instance"] != "owned" {
		t.Fatal(u, err)
	}
	if err = c.RemoveImage(context.Background(), "core:latest"); err == nil || calls != 1 {
		t.Fatal("non-ID deletion accepted", err, calls)
	}
	if err = c.RemoveImage(context.Background(), id); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
