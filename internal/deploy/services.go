package deploy

import (
	"context"
	"slices"

	"github.com/jeedom/jeego/internal/tasks"
)

// A service definition owns its image, mounts and supported operations. API
// clients can select a known type, never provide a Docker specification.
type ServiceDefinition struct {
	ID      string                                `json:"id"`
	Actions []string                              `json:"actions"`
	Status  func(context.Context) ServiceStatus   `json:"-"`
	Work    func(string) tasks.Work               `json:"-"`
	Logs    func(context.Context) (string, error) `json:"-"`
}

var mosquittoActions = []string{"install", "start", "stop", "restart", "recreate", "update", "remove"}

func (m *Manager) Services() []ServiceDefinition {
	return []ServiceDefinition{{ID: "mosquitto", Actions: slices.Clone(mosquittoActions), Status: m.MosquittoStatus, Work: m.MosquittoWork, Logs: m.MosquittoLogs}}
}

func (m *Manager) ObserveServices(ctx context.Context) []ServiceStatus {
	result := make([]ServiceStatus, 0)
	for _, service := range m.Services() {
		status := service.Status(ctx)
		status.ID = service.ID
		result = append(result, status)
	}
	return result
}
