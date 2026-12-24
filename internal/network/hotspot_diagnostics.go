package network

import "strings"

// Radio and hotspot maintenance must not affect PrimaryInternet's routing/probe result: the
// cellular controller consumes it to decide whether Ethernet/Wi-Fi needs backup.
func (m *Manager) setNetworkDiagnostic(component string, err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	m.mu.Lock()
	if m.diagnostics == nil {
		m.diagnostics = map[string]string{}
	}
	changed := m.diagnostics[component] != message
	m.diagnostics[component] = message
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
		if message := m.diagnostics[component]; message != "" {
			messages = append(messages, message)
		}
	}
	return strings.Join(messages, " · ")
}
