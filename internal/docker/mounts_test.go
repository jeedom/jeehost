package docker

import (
	"encoding/json"
	"testing"
)

func TestNonVolumeMountsDoNotSendVolumeOnlyOptions(t *testing.T) {
	for _, mount := range []VolumeMount{
		{Type: "bind", Source: "/mqtt2/data", Target: "/config", ReadOnly: true},
		{Type: "tmpfs", Target: "/mosquitto/log"},
		{Type: "volume", Source: "mqtt-data", Target: "/mosquitto/data", VolumeOptions: &VolumeOptions{NoCopy: true}},
	} {
		data, err := json.Marshal(mount)
		if err != nil {
			t.Fatal(err)
		}
		var actual map[string]json.RawMessage
		if err = json.Unmarshal(data, &actual); err != nil {
			t.Fatal(err)
		}
		_, options := actual["VolumeOptions"]
		if options != (mount.Type == "volume") {
			t.Fatal("Docker rejects volume options on bind/tmpfs mounts", string(data))
		}
	}
}
