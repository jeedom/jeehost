package docker

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func progressEvent(id, status string, current, total int64) pullEvent {
	event := pullEvent{ID: id, Status: status}
	event.ProgressDetail.Current, event.ProgressDetail.Total = current, total
	return event
}

func TestPullProgressTracksParallelLayersAndThrottlesWrites(t *testing.T) {
	var messages []string
	p := newPullProgress(func(message string, _ int) error { messages = append(messages, message); return nil })
	now := time.Unix(100, 0)
	p.update(progressEvent("aaaaaaaaaaaa", "Downloading", 10<<20, 20<<20))
	if err := p.flush(now, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "50 % (10.0 Mio / 20.0 Mio)") {
		t.Fatal(messages)
	}
	p.update(progressEvent("bbbbbbbbbbbb", "Already exists", 0, 0))
	p.update(progressEvent("aaaaaaaaaaaa", "Download complete", 0, 0))
	p.update(progressEvent("aaaaaaaaaaaa", "Extracting", 30<<20, 100<<20))
	if err := p.flush(now.Add(time.Second), false); err != nil || len(messages) != 1 {
		t.Fatal("progress written too frequently", messages, err)
	}
	if err := p.flush(now.Add(2*time.Second), false); err != nil || len(messages) != 2 {
		t.Fatal(messages, err)
	}
	if !strings.Contains(messages[1], "2 couches détectées · 2 téléchargées · 1 extraites") || !strings.Contains(messages[1], "Extraction : 30 %") {
		t.Fatal(messages)
	}
	p.update(progressEvent("aaaaaaaaaaaa", "Pull complete", 0, 0))
	if err := p.flush(now.Add(2100*time.Millisecond), true); err != nil || len(messages) != 3 || !strings.Contains(messages[2], "2 extraites") {
		t.Fatal(messages, err)
	}
	if err := p.flush(now.Add(4*time.Second), true); err != nil || len(messages) != 3 {
		t.Fatal("unchanged progress emitted again", messages, err)
	}
}

func TestPullProgressDoesNotLeakRegistryTextOrInventMissingPercentages(t *testing.T) {
	p := newPullProgress(func(string, int) error { return nil })
	p.update(progressEvent("private-secret", "Downloading", 1, 2))
	p.update(progressEvent("aaaaaaaaaaaa", "https://registry/?token=secret", 1, 2))
	if p.latest != "" || len(p.layers) != 0 {
		t.Fatal("untrusted registry text accepted", p.latest)
	}
	p.update(progressEvent("aaaaaaaaaaaa", "Downloading", 1024, 0))
	if strings.Contains(p.latest, "%") || !strings.Contains(p.latest, "1.0 Kio") {
		t.Fatal(p.latest)
	}
	p.update(progressEvent("aaaaaaaaaaaa", "Downloading", -1, 0))
	if strings.Contains(p.latest, "%") || strings.Contains(p.latest, "-1") {
		t.Fatal(p.latest)
	}
	p.update(progressEvent("aaaaaaaaaaaa", "Extracting", math.MaxInt64, 1))
	if !strings.Contains(p.latest, "100 %") {
		t.Fatal(p.latest)
	}
}

func TestPullReportsBeforeStreamClosesAndFlushesFinalState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	messages := make(chan string, 4)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("platform") != "linux/arm64" || r.URL.Query().Get("fromImage") != "ghcr.io/jeedom/core@"+testPullDigest {
			t.Error(r.URL)
		}
		enc := json.NewEncoder(w)
		_ = enc.Encode(progressEvent("aaaaaaaaaaaa", "Downloading", 10<<20, 20<<20))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-ctx.Done():
			return
		}
		_ = enc.Encode(progressEvent("aaaaaaaaaaaa", "Pull complete", 0, 0))
	})
	result := make(chan error, 1)
	go func() {
		result <- c.Pull(ctx, "ghcr.io/jeedom/core@"+testPullDigest, "arm64", func(message string) error { messages <- message; return nil })
	}()
	select {
	case message := <-messages:
		if !strings.Contains(message, "50 %") {
			t.Error(message)
		}
	case <-ctx.Done():
		t.Fatal("no progress before stream closed")
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		if !strings.Contains(message, "1 extraites") {
			t.Fatal(message)
		}
	default:
		t.Fatal("final progress missing")
	}
}

const testPullDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestPullProgressPersistenceFailureAbortsDownload(t *testing.T) {
	want := errors.New("cannot save task")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(progressEvent("aaaaaaaaaaaa", "Downloading", 1, 2))
	})
	if err := c.Pull(context.Background(), "ghcr.io/jeedom/core@"+testPullDigest, "arm64", func(string) error { return want }); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestImagePullPercentWeightsDownloadAndExtractionAcrossLayers(t *testing.T) {
	var percent int
	p := newPullProgress(func(_ string, x int) error { percent = x; return nil })
	const small, large = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	p.layers[small], p.layers[large] = pullLayer{size: 100}, pullLayer{size: 900}
	check := func(event pullEvent, want int) {
		t.Helper()
		p.update(event)
		if err := p.flush(time.Now(), true); err != nil || percent != want {
			t.Fatalf("%s: got %d, want %d: %v", event.Status, percent, want, err)
		}
	}
	check(progressEvent(small, "Already exists", 0, 0), 10)
	check(progressEvent(large, "Downloading", 400, 900), 30)
	check(progressEvent("sha256:"+strings.Repeat("b", 64), "Downloading", 100, 900), 30)
	check(progressEvent(large, "Download complete", 0, 0), 55)
	check(progressEvent(large, "Extracting", 1000, 2000), 77)
	check(progressEvent(large, "Pull complete", 0, 0), 99)
	if len(p.layers) != 2 {
		t.Fatal("duplicate layer", p.layers)
	}
}

func TestImagePullWithoutManifestOrByteTotals(t *testing.T) {
	var result int
	p := newPullProgress(func(_ string, pc int) error { result = pc; return nil })
	p.update(progressEvent("aaaaaaaaaaaa", "Already exists", 0, 0))
	p.flush(time.Now(), true)
	if result != 0 {
		t.Fatal("cached layer alone", result)
	}
	p.update(progressEvent("bbbbbbbbbbbb", "Pulling fs layer", 0, 0))
	p.update(progressEvent("cccccccccccc", "Pulling fs layer", 0, 0))
	p.update(progressEvent("bbbbbbbbbbbb", "Download complete", 0, 0))
	p.flush(time.Now(), true)
	if result != 50 {
		t.Fatal("fallback to completed phases", result)
	}
	p.update(progressEvent("dddddddddddd", "Downloading", 0, 400))
	p.flush(time.Now(), true)
	if result != 50 {
		t.Fatal("late layer regressed progress", result)
	}
}
