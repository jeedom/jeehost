package service

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"time"
)

// ControlClient ouvre les requêtes HTTP locales sur le socket root
// control.sock du service. Fermer les connexions inactives après usage avec
// CloseIdleConnections. Un délai nul laisse le contexte de la requête borner
// l'échange.
func ControlClient(runtimeDir string, timeout time.Duration) *http.Client {
	socket := filepath.Join(runtimeDir, "control.sock")
	transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return &http.Client{Transport: transport, Timeout: timeout}
}
