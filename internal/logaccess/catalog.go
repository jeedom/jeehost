package logaccess

import (
	"context"
	"errors"
	"strings"

	"github.com/jeedom/jeego/internal/deploy"
	"github.com/jeedom/jeego/internal/host"
	"github.com/jeedom/jeego/internal/logs"
)

type Source struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
}

var ErrUnknown = errors.New("source de journaux inconnue")
var ErrBusy = errors.New("trop de lectures simultanées ; réessayez dans un instant")

type Catalog struct {
	Host         *host.Controller
	Installation *deploy.Manager
}

func (c Catalog) Sources(services []deploy.ServiceStatus, external deploy.ExternalReport) []Source {
	sources := make([]Source, 0)
	if c.Host != nil {
		for _, s := range host.JournalSources() {
			sources = append(sources, Source{ID: s.ID, Label: s.Label})
		}
	}
	if c.Installation == nil {
		return sources
	}
	sources = append(sources, Source{ID: "jeedom", Label: "Conteneur Jeedom"})
	for _, service := range services {
		if !service.Installed || service.Removed {
			continue
		}
		for _, member := range service.Containers {
			if member.ContainerID == "" || member.Status == "missing" {
				continue
			}
			label := service.Name
			if label == "" {
				label = service.ID
			}
			if len(service.Containers) > 1 {
				label += " / " + member.ID
			}
			sources = append(sources, Source{ID: "service:" + service.ID + ":" + member.ID, Label: label, Group: "Services Jeego"})
		}
	}
	for _, container := range external.Containers {
		if container.ID == "" || container.Status == "interrupted" {
			continue
		}
		label := container.Name
		if container.Project != "" {
			label = container.Project + " / " + label
		}
		sources = append(sources, Source{ID: "container:" + container.ID, Label: label, Group: "Autres conteneurs"})
	}
	return sources
}

// Read resolves only IDs from the current catalogue. Docker readers still
// recheck each target under the operation lock, since observations can lag.
func (c Catalog) Read(ctx context.Context, services []deploy.ServiceStatus, external deploy.ExternalReport, id string, before ...string) (logs.Snapshot, error) {
	for _, source := range c.Sources(services, external) {
		if source.ID != id {
			continue
		}
		switch prefix, value, _ := strings.Cut(id, ":"); prefix {
		case "jeedom":
			return c.Installation.LogSnapshot(ctx, id, before...)
		case "container":
			return c.Installation.ExternalLogs(ctx, value, before...)
		case "service":
			service, member, _ := strings.Cut(value, ":")
			if service == "mosquitto" {
				return c.Installation.LogSnapshot(ctx, service, before...)
			}
			return c.Installation.ServiceLogSnapshot(ctx, service, member, before...)
		default:
			if len(before) > 0 {
				return c.Host.LogPage(ctx, id, before[0])
			}
			return c.Host.Logs(ctx, id)
		}
	}
	return logs.Snapshot{}, ErrUnknown
}
