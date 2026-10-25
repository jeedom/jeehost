package network

import "strings"

// AP maintenance must not poison PrimaryInternet's routing/probe result: the
// cellular controller consumes it to decide whether Ethernet/Wi-Fi needs backup.
func (m *Manager) hotspotDiagnostic(component string, err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	m.mu.Lock()
	if m.hotspotDiagnostics == nil {
		m.hotspotDiagnostics = map[string]string{}
	}
	changed := m.hotspotDiagnostics[component] != message
	m.hotspotDiagnostics[component] = message
	m.mu.Unlock()
	if changed && message != "" && m.Diagnostic != nil {
		m.Diagnostic(message)
	}
}

func (m *Manager) hotspotDiagnosticMessage() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	messages := []string{}
	for _, component := range []string{"radio", "firewall"} {
		if message := m.hotspotDiagnostics[component]; message != "" {
			messages = append(messages, message)
		}
	}
	return strings.Join(messages, " · ")
}
