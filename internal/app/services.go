package app

import "github.com/jeedom/jeehost/internal/deploy"

// The operation lock prevents observation, not execution of existing containers.
// Keep the last successful snapshot across HTTP clients and page reloads. Genuine
// Docker errors still replace the cached state as soon as observation can run.
func retainServiceObservations(previous, current []deploy.ServiceStatus) []deploy.ServiceStatus {
	result := make([]deploy.ServiceStatus, len(current))
	for i, next := range current {
		result[i] = next
		if next.Status != "busy" {
			continue
		}
		result[i].ObservationBusy = true
		result[i].Error = ""
		for _, last := range previous {
			if last.ID != next.ID || last.Status == "busy" {
				continue
			}
			result[i] = last
			result[i].ObservationBusy = true
			break
		}
	}
	return result
}
