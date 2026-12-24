package network

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHotspotDiagnosticsDoNotSuspendPrimaryInternetOrCellular(t *testing.T) {
	m, _ := fixture(t)
	m.priority = PriorityReport{CheckedAt: m.Now(), Online: true, Selected: "eth0"}
	var notes []string
	m.Diagnostic = func(reason string) { notes = append(notes, reason); _ = m.hotspotDiagnosticMessage() }
	for n := 0; n < 3; n++ {
		m.setNetworkDiagnostic("radio", errors.New("radio hotspot indisponible"))
	}
	m.setNetworkDiagnostic("firewall", errors.New("partage hotspot indisponible"))
	if ok, err := m.PrimaryInternet(context.Background()); err != nil || !ok {
		t.Fatal("hotspot blocked primary Internet", ok, err)
	}
	if len(notes) != 2 || !strings.Contains(m.hotspotDiagnosticMessage(), "radio") || !strings.Contains(m.hotspotDiagnosticMessage(), "partage") {
		t.Fatal(notes, m.hotspotDiagnosticMessage())
	}
	m.setNetworkDiagnostic("radio", nil)
	if message := m.hotspotDiagnosticMessage(); strings.Contains(message, "radio") || !strings.Contains(message, "partage") {
		t.Fatal(message)
	}
	m.setNetworkDiagnostic("firewall", nil)
	if m.hotspotDiagnosticMessage() != "" {
		t.Fatal("resolved diagnostics retained")
	}
}

func TestHotspotRadioInventoryFailureDoesNotPoisonFailover(t *testing.T) {
	m, _, _, _ := hotspotFixture(t)
	m.priority = PriorityReport{CheckedAt: m.Now(), Online: false}
	original := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "UUID,TYPE,AUTOCONNECT,DEVICE,FILENAME") {
			return "", errors.New("inventory unavailable")
		}
		return original(ctx, name, args...)
	}
	m.ReconcileHotspotRadio(context.Background())
	if ok, err := m.PrimaryInternet(context.Background()); err != nil || ok {
		t.Fatal("hotspot suppressed the 4G decision", ok, err)
	}
	if m.hotspotDiagnosticMessage() == "" {
		t.Fatal("hotspot failure was silently discarded")
	}
}
