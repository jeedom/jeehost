package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

func TestLogsDecodeStreamsAndRejectTruncation(t *testing.T) {
	for _, broken := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("tail") != "100" || r.URL.Query().Get("follow") != "" {
				t.Error("unbounded log request")
			}
			for _, message := range []struct {
				stream byte
				text   string
			}{{1, "broker started\n"}, {2, "warning\n"}} {
				var header [8]byte
				header[0] = message.stream
				binary.BigEndian.PutUint32(header[4:], uint32(len(message.text)))
				w.Write(header[:])
				if !broken {
					w.Write([]byte(message.text))
				}
			}
		}))
		c := &Client{Base: s.URL, API: "/v1.47", HTTP: s.Client()}
		logs, err := c.Logs(context.Background(), "broker")
		s.Close()
		if broken && err == nil {
			t.Fatal("truncated log accepted")
		}
		if !broken && (err != nil || logs != "broker started\nwarning\n") {
			t.Fatal(logs, err)
		}
	}
}

// The decoder must bound actual bytes, rather than trusting tail=300 or a
// potentially hostile frame length. A multi-gigabyte log entry stays bounded.
func TestLogSnapshotsBoundWireBytesAndOversizedFrames(t *testing.T) {
	for _, tty := range []bool{false, true} {
		payload := strings.NewReader(strings.Repeat("x", 8*logs.MaxBytes))
		var body io.Reader = payload
		if !tty {
			var header [8]byte
			header[0] = 1
			binary.BigEndian.PutUint32(header[4:], ^uint32(0))
			body = io.MultiReader(bytes.NewReader(header[:]), payload)
		}
		snapshot, err := decodeLogs(body, tty)
		if err != nil || !snapshot.Truncated || len(snapshot.Logs) > logs.MaxBytes {
			t.Fatal(len(snapshot.Logs), snapshot.Truncated, err)
		}
		if payload.Len() < 4*logs.MaxBytes {
			t.Fatal("read past wire budget")
		}
	}
}

func TestLogSnapshotRequestsTailAndCancellation(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("tail") != "300" || q.Get("follow") != "" || q.Get("timestamps") != "true" {
			t.Error("unbounded request", q)
		}
		w.Write([]byte("tty output\n"))
	}))
	defer s.Close()
	c := &Client{Base: s.URL, API: "/v1.47", HTTP: s.Client()}
	out, err := c.LogSnapshot(context.Background(), "jeedom", true)
	if err != nil || out.Logs != "tty output\n" || out.Truncated {
		t.Fatal(out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = c.LogSnapshot(ctx, "jeedom", true); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestDockerExportKeepsMoreThanLiveViewAndRetriesOversizedResponses(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "wire-limit"}[oversized], func(t *testing.T) {
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				tail := r.URL.Query().Get("tail")
				if r.URL.Query().Get("follow") != "" {
					t.Error("follow must stay disabled")
				}
				if oversized && tail == "all" {
					io.Copy(w, io.LimitReader(zeroReader{}, 4*logs.ExportMaxBytes+100))
					return
				}
				if !oversized && tail != "all" {
					t.Error("unnecessary truncation")
				}
				io.WriteString(w, strings.Repeat("entry\n", 2000)+"LATEST\n")
			}))
			defer s.Close()
			c := &Client{Base: s.URL, API: "/v1.47", HTTP: s.Client()}
			out, err := c.ExportLog(context.Background(), "jeedom", true)
			if err != nil || strings.Count(out.Logs, "\n") != 2001 || !strings.HasSuffix(out.Logs, "LATEST\n") || out.Truncated != oversized {
				t.Fatal(len(out.Logs), out.Truncated, err)
			}
			if oversized && calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestDockerLogPagesKeepEntriesAtTheSameTimestamp(t *testing.T) {
	const boundary = "2026-11-18T08:00:00.000000001Z"
	const older = "2026-11-18T07:59:59.000000001Z older"
	const earlier = boundary + " same timestamp, earlier"
	const first = boundary + " same timestamp, first displayed"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		query := r.URL.Query()
		if query.Get("until") == "" {
			if query.Get("tail") != "301" {
				t.Error("initial read does not select the tail", query)
			}
			io.WriteString(w, earlier+"\n"+first+"\n"+strings.Repeat("2026-11-18T08:00:01Z latest\n", 299))
			return
		}
		if query.Get("tail") != "all" || query.Get("until") != boundary {
			t.Error("wrong history boundary", query)
		}
		io.WriteString(w, older+"\n"+earlier+"\n"+first+"\n")
	}))
	defer server.Close()
	client := &Client{Base: server.URL, API: "/v1.47", HTTP: server.Client()}
	page, err := client.LogPage(context.Background(), "original", true, "")
	if err != nil || !strings.HasPrefix(page.Logs, first+"\n") || page.PreviousCursor == "" {
		t.Fatal("tail page missing the cursor", err)
	}
	prev, err := client.LogPage(context.Background(), "original", true, page.PreviousCursor)
	if err != nil || prev.Logs != older+"\n"+earlier || prev.PreviousCursor != "" {
		t.Fatal("missing or duplicated history", prev, err)
	}
	if _, err := client.LogPage(context.Background(), "replacement", true, page.PreviousCursor); err == nil || calls != 2 {
		t.Fatal("cursor reused on a replacement container", err)
	}
}

// fakeDockerHistory sert des lignes horodatées filtrées par since/until
// inclusifs, comme le moteur Docker en mode TTY.
func fakeDockerHistory(t *testing.T, entries []time.Time, reads *[]time.Duration, until time.Time) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		since := time.Time{}
		if value := query.Get("since"); value != "" {
			parsed, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				t.Error("since illisible", value)
			}
			since = parsed
			*reads = append(*reads, until.Sub(since))
		}
		limit, _ := time.Parse(time.RFC3339Nano, query.Get("until"))
		for _, at := range entries {
			if at.Before(since) || at.After(limit) {
				continue
			}
			if _, err := fmt.Fprintf(w, "%s %s\n", at.Format(time.RFC3339Nano), strings.Repeat("x", 90)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return &Client{Base: server.URL, API: "/v1.47", HTTP: server.Client()}
}

func historyCursor(t *testing.T, id string, until time.Time) string {
	t.Helper()
	token, err := json.Marshal(logCursor{Container: id, Until: until, Skip: 1})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(token)
}

func TestDockerLogHistoryWidensEmptyWindows(t *testing.T) {
	previous := logPageWireLimit
	logPageWireLimit = 200_000
	defer func() { logPageWireLimit = previous }()
	until := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	entries := []time.Time{}
	// Historique ancien volumineux, puis un bloc lisible trois jours avant le
	// curseur et aucune entrée dans les dernières 24 h.
	for i := range 4000 {
		entries = append(entries, until.Add(-20*24*time.Hour+time.Duration(i)*time.Second))
	}
	for i := range 500 {
		entries = append(entries, until.Add(-3*24*time.Hour+time.Duration(i)*time.Second))
	}
	entries = append(entries, until)
	reads := []time.Duration{}
	client := fakeDockerHistory(t, entries, &reads, until)
	page, err := client.LogPage(context.Background(), "c", true, historyCursor(t, "c", until))
	if err != nil || page.Logs == "" || page.PreviousCursor == "" {
		t.Fatal("historique ancien inaccessible", err)
	}
	if !strings.Contains(page.Logs, until.Add(-3*24*time.Hour+499*time.Second).Format(time.RFC3339Nano)) {
		t.Fatal("page la plus récente absente")
	}
	if len(reads) != 2 || reads[0] != 24*time.Hour || reads[1] != 7*24*time.Hour {
		t.Fatal("fenêtres inattendues", reads)
	}
}

func TestDockerLogHistoryBisectsBetweenFullAndEmptyWindows(t *testing.T) {
	previous := logPageWireLimit
	logPageWireLimit = 200_000
	defer func() { logPageWireLimit = previous }()
	until := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	entries := []time.Time{}
	for i := range 4000 {
		entries = append(entries, until.Add(-20*time.Hour+time.Duration(i)*15*time.Second))
	}
	entries = append(entries, until)
	reads := []time.Duration{}
	client := fakeDockerHistory(t, entries, &reads, until)
	page, err := client.LogPage(context.Background(), "c", true, historyCursor(t, "c", until))
	if err != nil || page.Logs == "" || page.PreviousCursor == "" {
		t.Fatal("historique dense inaccessible", err, reads)
	}
	if len(reads) < 3 || reads[0] != 24*time.Hour || reads[1] != time.Hour {
		t.Fatal("fenêtres inattendues", reads)
	}
}

func TestDockerLogHistoryReportsUnreachableEntries(t *testing.T) {
	previous := logPageWireLimit
	logPageWireLimit = 200_000
	defer func() { logPageWireLimit = previous }()
	until := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	entries := []time.Time{}
	// Horodatages d'avant l'heure réseau (box sans RTC) : hors des fenêtres.
	for i := range 4000 {
		entries = append(entries, time.Unix(int64(i), 0).UTC())
	}
	entries = append(entries, until)
	reads := []time.Duration{}
	client := fakeDockerHistory(t, entries, &reads, until)
	_, err := client.LogPage(context.Background(), "c", true, historyCursor(t, "c", until))
	if !errors.Is(err, errLogHistoryNotFound) {
		t.Fatal(err, reads)
	}
	dense := []time.Time{}
	for range 4000 {
		dense = append(dense, until)
	}
	reads = nil
	client = fakeDockerHistory(t, dense, &reads, until)
	if _, err := client.LogPage(context.Background(), "c", true, historyCursor(t, "c", until)); !errors.Is(err, errLogHistoryTooDense) {
		t.Fatal(err, reads)
	}
}
