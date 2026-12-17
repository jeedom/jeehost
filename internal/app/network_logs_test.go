package app

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/tasks"
)

func TestNetworkTaskJournalUsesPublicMessagesAndFiltersOtherTasks(t *testing.T) {
	var out bytes.Buffer
	emit := networkTaskEvents(slog.New(slog.NewJSONHandler(&out, nil)))
	for _, event := range []tasks.Event{
		{ID: "1", Kind: "cellular-reconcile", Status: "running", Message: "Internet utilise le secours 4G ; réseau local conservé"},
		{ID: "2", Kind: "cellular-reconcile", Status: "running", Message: "Connexion principale rétablie ; 4G en attente"},
		{ID: "3", Kind: "network-manager-install", Status: "failed", Message: "Installation indisponible"},
		{ID: "4", Kind: "network-change", Status: "interrupted", Message: "Opération interrompue"},
		{ID: "5", Kind: "diagnostic", Status: "running", Message: "UNRELATED"},
	} {
		emit(event)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || strings.Contains(out.String(), "UNRELATED") {
		t.Fatal(out.String())
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		level := "INFO"
		if i >= 2 {
			level = "ERROR"
		}
		if entry["subsystem"] != "network" || entry["level"] != level || entry["time"] == "" || entry["task_id"] == nil {
			t.Fatal(entry)
		}
	}
}

func TestJeedomTaskJournalIncludesRecoveryAndBootKeyFailures(t *testing.T) {
	var out bytes.Buffer
	emit := networkTaskEvents(slog.New(slog.NewJSONHandler(&out, nil)))
	for _, kind := range []string{"jeedom-recover", "jeedom-boot", "api-boot-rotate"} {
		emit(tasks.Event{ID: "recovery", Kind: kind, Status: "failed", Message: "Démarrage refusé : stockage indisponible"})
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatal(out.String())
	}
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["subsystem"] != "jeedom" || entry["level"] != "ERROR" || entry["task_id"] != "recovery" {
			t.Fatal(entry)
		}
	}
}
