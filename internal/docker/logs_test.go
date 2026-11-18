package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"github.com/jeedom/jeego/internal/logs"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
