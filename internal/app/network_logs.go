package app

import (
	"log/slog"
	"strings"

	"github.com/jeedom/jeehost/internal/tasks"
)

func networkTaskEvents(logger *slog.Logger) func(tasks.Event) {
	return func(event tasks.Event) {
		subsystem := "network"
		if strings.HasPrefix(event.Kind, "jeedom-") || event.Kind == "api-boot-rotate" {
			subsystem = "jeedom"
		} else if !strings.HasPrefix(event.Kind, "network-") && !strings.HasPrefix(event.Kind, "cellular-") {
			return
		}
		attrs := []any{"subsystem", subsystem, "task", event.Kind, "task_id", event.ID, "status", event.Status}
		if event.Status == "failed" || event.Status == "interrupted" {
			logger.Error(event.Message, attrs...)
		} else {
			logger.Info(event.Message, attrs...)
		}
	}
}
