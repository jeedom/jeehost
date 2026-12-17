package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jeedom/jeehost/internal/auth"
)

type permitBackend struct{}

func (permitBackend) Authenticate(context.Context, string) error           { return nil }
func (permitBackend) ChangePassword(context.Context, string, string) error { return nil }
func TestInteractivePTYResizeFlowControlAndRevocation(t *testing.T) {
	hub := New()
	hub.Command = func() *exec.Cmd {
		return exec.Command("/bin/sh", "-c", "printf 'READY\\n'; read -r line; printf 'REPLY:%s\\n' \"$line\"; stty size; sleep 30")
	}
	sessions, _ := auth.New(permitBackend{}, "", "test", nil)
	defer sessions.Close()
	_, session, err := sessions.Login(context.Background(), "fixture", "peer")
	if err != nil {
		t.Fatal(err)
	}
	token, err := hub.Ticket(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	service, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hub.Serve(w, r, session, service) }))
	defer server.Close()
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(server.URL, "https"), &websocket.DialOptions{HTTPClient: server.Client(), HTTPHeader: http.Header{"Origin": []string{server.URL}}, Subprotocols: []string{"jeehost-console", token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, data, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(data), "READY") {
		t.Fatal("PTY unavailable", string(data), err)
	}
	if err = wsjson.Write(ctx, conn, map[string]any{"type": "resize", "cols": 100, "rows": 35}); err != nil {
		t.Fatal(err)
	}
	wsjson.Write(ctx, conn, map[string]string{"type": "ack"})
	wsjson.Write(ctx, conn, map[string]string{"type": "input", "data": "hello\n"})
	output := ""
	for !strings.Contains(output, "35 100") {
		_, data, err = conn.Read(ctx)
		if err != nil {
			t.Fatal(output, err)
		}
		output += string(data)
		wsjson.Write(ctx, conn, map[string]string{"type": "ack"})
	}
	if !strings.Contains(output, "REPLY:hello") {
		t.Fatal("input not delivered", output)
	}
	if _, err = hub.Ticket(session.ID); err == nil {
		t.Fatal("duplicate console accepted")
	}
	if err = sessions.Logout(session.ID); err != nil {
		t.Fatal(err)
	}
	// Logout cancels the server asynchronously. Drain any PTY frame already in
	// flight, but still require the WebSocket to close promptly after revocation.
	revoked, stopRevoked := context.WithTimeout(ctx, time.Second)
	defer stopRevoked()
	for {
		if _, _, err = conn.Read(revoked); err != nil {
			break
		}
	}
	if revoked.Err() != nil {
		t.Fatal("console survived logout", err)
	}
	// The slot must be released when the shell exits, without requiring a restart.
	deadline := time.Now().Add(3 * time.Second)
	for {
		hub.mu.Lock()
		active := hub.active[session.ID]
		hub.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("PTY leaked after logout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if hub.reserve(session.ID, token) {
		t.Fatal("console ticket was reusable")
	}
}
func TestTicketsAreBoundToSessionsAndExpire(t *testing.T) {
	hub := New()
	token, _ := hub.Ticket("one")
	if hub.reserve("two", token) {
		t.Fatal("foreign session used ticket")
	}
	token, _ = hub.Ticket("one")
	hub.mu.Lock()
	for key, item := range hub.tickets {
		item.Expires = time.Now().Add(-time.Second)
		hub.tickets[key] = item
	}
	hub.mu.Unlock()
	if hub.reserve("one", token) {
		t.Fatal("expired ticket accepted")
	}
}
