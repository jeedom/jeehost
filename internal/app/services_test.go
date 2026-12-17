package app

import (
	"reflect"
	"testing"

	"github.com/jeedom/jeehost/internal/deploy"
	"github.com/jeedom/jeehost/internal/docker"
)

func TestServiceObservationDuringOtherInstallationKeepsLastState(t *testing.T) {
	cpu := 1.25
	previous := []deploy.ServiceStatus{{ID: "mosquitto", Name: "Mosquitto", Status: "running", Installed: true, ConfigReady: true, Image: "broker:2", PinnedImage: "pinned", Resources: &docker.Resources{CPUPercent: &cpu}, Disk: &deploy.DiskResources{Bytes: 42}}, {ID: "redis", Status: "not-installed"}}
	current := []deploy.ServiceStatus{{ID: "mosquitto", Status: "busy", Error: "Une opération est en cours"}, {ID: "redis", Status: "busy"}}
	result := retainServiceObservations(previous, current)
	if result[0].Status != "running" || !result[0].Installed || !result[0].ConfigReady || !result[0].ObservationBusy || result[0].Resources.CPUPercent != &cpu || result[0].Disk.Bytes != 42 || result[0].Error != "" {
		t.Fatal(result)
	}
	if result[1].Installed || result[1].Status != "not-installed" || !result[1].ObservationBusy {
		t.Fatal("busy service invented", result[1])
	}
	if !reflect.DeepEqual(result, retainServiceObservations(result, current)) {
		t.Fatal("repeated contention discarded state")
	}
	if previous[0].ObservationBusy || current[0].Status != "busy" {
		t.Fatal("input snapshots mutated")
	}
	after := retainServiceObservations(result, []deploy.ServiceStatus{{ID: "mosquitto", Status: "exited", Installed: true}, {ID: "redis", Status: "running", Installed: true}})
	if after[0].ObservationBusy || after[0].Status != "exited" || after[1].Status != "running" {
		t.Fatal("new observation not applied", after)
	}
	failed := retainServiceObservations(previous, []deploy.ServiceStatus{{ID: "mosquitto", Status: "unavailable", Error: "Docker inaccessible"}})
	if failed[0].Status != "unavailable" || failed[0].Error != "Docker inaccessible" || failed[0].ObservationBusy {
		t.Fatal("real error hidden", failed)
	}
	unknown := retainServiceObservations(nil, current)
	if unknown[0].Status != "busy" || unknown[0].Error != "" || unknown[0].Installed || !unknown[0].ObservationBusy {
		t.Fatal("unknown state invented", unknown)
	}
}
