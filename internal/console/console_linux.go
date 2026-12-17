// Package console connects an authenticated web session to a bounded local PTY.
package console

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/jeedom/jeehost/internal/auth"
)

type ticket struct {
	Session string
	Expires time.Time
}
type Hub struct {
	mu      sync.Mutex
	tickets map[[32]byte]ticket
	active  map[string]bool
	slots   chan struct{}
	// Command is injected by tests; production always starts a fixed root shell.
	Command func() *exec.Cmd
}

func New() *Hub {
	return &Hub{tickets: make(map[[32]byte]ticket), active: make(map[string]bool), slots: make(chan struct{}, 4), Command: func() *exec.Cmd {
		cmd := exec.Command("/bin/bash", "--login")
		cmd.Dir = "/root"
		cmd.Env = []string{"HOME=/root", "USER=root", "LOGNAME=root", "SHELL=/bin/bash", "TERM=xterm-256color", "LANG=C.UTF-8", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
		return cmd
	}}
}
func (h *Hub) Ticket(session string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for key, t := range h.tickets {
		if !t.Expires.After(now) || t.Session == session {
			delete(h.tickets, key)
		}
	}
	if h.active[session] || len(h.tickets) >= 64 {
		return "", errors.New("Une console est déjà ouverte pour cette session")
	}
	token, err := auth.Random()
	if err != nil {
		return "", err
	}
	h.tickets[sha256.Sum256([]byte(token))] = ticket{Session: session, Expires: now.Add(30 * time.Second)}
	return token, nil
}
func (h *Hub) reserve(session, token string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	t, ok := h.tickets[key]
	delete(h.tickets, key)
	if !ok || t.Session != session || !t.Expires.After(time.Now()) || h.active[session] {
		return false
	}
	select {
	case h.slots <- struct{}{}:
		h.active[session] = true
		return true
	default:
		return false
	}
}
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, session auth.Session, service context.Context) {
	protocols := strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")
	for i := range protocols {
		protocols[i] = strings.TrimSpace(protocols[i])
	}
	if len(protocols) != 2 || protocols[0] != "jeehost-console" || len(protocols[1]) != 64 || r.Header.Get("Origin") == "" || !h.reserve(session.ID, protocols[1]) {
		http.Error(w, "Console non autorisée ou déjà ouverte", http.StatusForbidden)
		return
	}
	defer func() { h.mu.Lock(); delete(h.active, session.ID); h.mu.Unlock(); <-h.slots }()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"jeehost-console"}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(service)
	defer cancel()
	stop := context.AfterFunc(session.Context(), cancel)
	defer stop()
	if session.Context().Err() != nil {
		return
	}
	cmd := h.Command()
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		conn.Close(websocket.StatusInternalError, "Impossible d’ouvrir le terminal")
		return
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGHUP)
		_ = terminal.Close()
		select {
		case <-exited:
		case <-time.After(500 * time.Millisecond):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	}()
	// Closing a session also interrupts blocked PTY reads and WebSocket readers.
	stopIO := context.AfterFunc(ctx, func() { _ = conn.CloseNow(); _ = terminal.Close() })
	defer stopIO()
	conn.SetReadLimit(16 << 10)
	ack := make(chan struct{}, 1)
	go func() {
		defer cancel()
		buffer := make([]byte, 16<<10)
		for {
			n, err := terminal.Read(buffer)
			if n > 0 {
				writeCtx, writeCancel := context.WithTimeout(ctx, 10*time.Second)
				e := conn.Write(writeCtx, websocket.MessageBinary, buffer[:n])
				writeCancel()
				if e != nil {
					return
				}
				// Browser acknowledges only after xterm has rendered this chunk. This bounds
				// both Go memory and xterm's pending write queue even for commands like yes.
				timer := time.NewTimer(30 * time.Second)
				select {
				case <-ack:
					if !timer.Stop() {
						<-timer.C
					}
				case <-timer.C:
					return
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			return
		}
		var message struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if json.Unmarshal(data, &message) != nil {
			return
		}
		switch message.Type {
		case "input":
			if len(message.Data) > 4096 {
				return
			}
			if _, err = terminal.Write([]byte(message.Data)); err != nil {
				return
			}
		case "resize":
			if message.Cols < 2 || message.Rows < 2 || message.Cols > 500 || message.Rows > 200 {
				return
			}
			if pty.Setsize(terminal, &pty.Winsize{Cols: message.Cols, Rows: message.Rows}) != nil {
				return
			}
		case "ack":
			select {
			case ack <- struct{}{}:
			default:
			}
		default:
			return
		}
	}
}
