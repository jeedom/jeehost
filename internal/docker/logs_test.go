package docker

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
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
