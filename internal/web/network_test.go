package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/network"
	"github.com/jeedom/jeehost/internal/tasks"
)

func TestNetworkHTTPGuardsConfirmationAndSecretBoundary(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	nm := network.New(tm)
	nm.Root = filepath.Join(root, "host")
	if e := os.MkdirAll(filepath.Join(nm.Root, "sys/class/net/eth0/device"), 0700); e != nil {
		t.Fatal(e)
	}
	observation := false
	c := config.Default()
	h, e := newTestHandler(t, Options{Context: context.Background(), Tasks: tm, Network: nm, Snapshot: func() Status { return Status{Observation: observation, Config: c} }})
	if e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	call := func(path, body, token string, addr net.Addr) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		r.Header.Set("X-Forwarded-For", "192.168.1.20")
		if addr != nil {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	valid := `{"interface":"eth0","mode":"dhcp"}`
	if w = call("/api/v1/network/apply", valid, "", nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("/api/v1/network/apply", `{"interface":"eth0","mode":"static","address":"127.0.0.2/24"}`, session.Token, nil); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	observation = true
	if w = call("/api/v1/network/apply", valid, session.Token, nil); w.Code != 409 {
		t.Fatal(w.Code)
	}
	observation = false
	c.Web.Address = "192.168.1.10"
	if w = call("/api/v1/network/apply", valid, session.Token, nil); w.Code != 409 {
		t.Fatal(w.Code)
	}
	c = config.Default()
	const internetCheckPath = "/api/v1/network/internet-check"
	if w = call(internetCheckPath, `{"enabled":false}`, "", nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call(internetCheckPath, `{}`, session.Token, nil); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call(internetCheckPath, `{"enabled":false}`, session.Token, nil); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	tm.Wait()
	if r := nm.PriorityStatus(); !r.ChecksDisabled || r.Online || r.Error != "" {
		t.Fatal(r)
	}
	id := "11111111-1111-4111-8111-111111111111"
	p := network.Pending{ID: id, Interface: "eth0", Manager: "NetworkManager", Phase: "waiting", Deadline: time.Now().Add(time.Minute), ExpectedIP: "192.168.1.20", Before: []byte("PRIVATE-OLD-CONFIG")}
	pendingPath := filepath.Join(root, "state", "network-pending.json")
	if e = atomicfile.WriteJSON(pendingPath, p); e != nil {
		t.Fatal(e)
	}
	body := `{"id":"` + id + `"}`
	if w = call("/api/v1/network/confirm", body, session.Token, &net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 81}); w.Code != 409 {
		t.Fatal("forwarded address accepted", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/status", nil))
	if strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), "before") {
		t.Fatal("private backup exposed", w.Body.String())
	}
	// A service restart/observation restriction must not prevent completing a valid change.
	observation = true
	if w = call("/api/v1/network/confirm", body, session.Token, &net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 81}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	p.Phase = "waiting"
	if e = atomicfile.WriteJSON(pendingPath, p); e != nil {
		t.Fatal(e)
	}
	if w = call("/api/v1/network/confirm", body, session.Token, &net.UnixAddr{Name: "control.sock", Net: "unix"}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestHotspotPasswordRequiresExplicitCSRFReadWithoutTaskOrCache(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	nm := network.New(tm)
	profile := "22222222-2222-4222-8222-222222222222"
	reads := 0
	nm.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			return profile + ":802-11-wireless:yes:wlan0:/etc/NetworkManager/system-connections/jeehost-" + profile + ".nmconnection", nil
		}
		if strings.Contains(line, "--show-secrets") {
			reads++
			return "saved-password", nil
		}
		values := map[string]string{"802-11-wireless.mode": "ap", "connection.id": "jeehost-" + profile, "connection.interface-name": "wlan0", "802-11-wireless.ssid": "Jeehost", "802-11-wireless-security.key-mgmt": "wpa-psk"}
		var rows []string
		for _, field := range strings.Split(args[8], ",") {
			rows = append(rows, field+":"+values[field])
		}
		return strings.Join(rows, "\n"), nil
	}
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: tm, Network: nm, Snapshot: func() Status { return Status{Config: config.Default()} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &session)
	for _, csrf := range []string{"", session.Token} {
		r := httptest.NewRequest("POST", "https://localhost/api/v1/hotspot/password", strings.NewReader(`{"profile":"`+profile+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", csrf)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if csrf == "" {
			if w.Code != 403 || reads != 0 {
				t.Fatal("secret read without CSRF", w.Code, reads)
			}
		} else if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), "saved-password") || reads != 1 {
			t.Fatal("private password response failed", w.Code)
		}
	}
	items, err := tm.List()
	if err != nil || len(items) != 0 {
		t.Fatal("secret read must not create a persisted task", err)
	}
}

func TestNetworkSetupHTTPGuardsAndPrivateState(t *testing.T) {
	root := t.TempDir()
	tm := tasks.New(filepath.Join(root, "state"), filepath.Join(root, "run"))
	nm := network.New(tm)
	nm.Root = filepath.Join(root, "host")
	nm.Run = func(context.Context, string, ...string) (string, error) {
		return "", fmt.Errorf("simulated unavailable")
	}
	observation := false
	h, err := newTestHandler(t, Options{Context: context.Background(), Tasks: tm, Network: nm, Snapshot: func() Status { return Status{Config: config.Default(), Observation: observation} }})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/session", nil))
	var session struct {
		Token string `json:"csrf_token"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	call := func(path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Jeehost-CSRF", token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/v1/network/setup", "/api/v1/network/setup/cancel"} {
		if w = call(path, "{}", ""); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
		if w = call(path, `{"packages":["arbitrary"]}`, session.Token); w.Code != 400 {
			t.Fatal(path, w.Code)
		}
	}
	observation = true
	if w = call("/api/v1/network/setup", "{}", session.Token); w.Code != 409 {
		t.Fatal(w.Code)
	}
	observation = false
	if w = call("/api/v1/network/setup", "{}", session.Token); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	tm.Wait()
	// The public report has only a bounded summary, never file images or secrets.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/network/status", nil))
	if strings.Contains(w.Body.String(), `"before"`) || strings.Contains(w.Body.String(), `"files"`) {
		t.Fatal(w.Body.String())
	}
}
