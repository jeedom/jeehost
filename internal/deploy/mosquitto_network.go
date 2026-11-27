package deploy

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeedom/jeego/internal/docker"
)

// A missing network records pre-0.15.2 host networking. Existing installations
// keep that mode until an explicit request configures published ports.
type MosquittoNetwork struct {
	Ports []ServicePort `json:"ports"`
}

func validateMosquittoNetwork(definition ServiceManifest, network *MosquittoNetwork) error {
	if network == nil {
		return nil
	}
	_, err := serviceWithPorts(definition, nil, map[string][]ServicePort{"broker": network.Ports})
	return err
}

func mosquittoDefinition(d ServiceManifest, network *MosquittoNetwork) ServiceManifest {
	d.Containers = slices.Clone(d.Containers)
	if network == nil {
		d.Containers[0].Network = "host"
		d.Containers[0].Ports, d.Containers[0].LocalPorts = nil, nil
	} else {
		d.Containers[0].Ports = network.Ports
	}
	return d
}

func (m *Manager) prepareMosquittoNetwork(ctx context.Context, e Engine, definition ServiceManifest, state MosquittoState, target *MosquittoNetwork, current docker.Container, exists bool) error {
	if target == nil {
		return nil
	}
	if err := checkMQTTBridgeConfig(state.ConfigRoot); err != nil {
		return err
	}
	n, ok := e.(serviceNetworkEngine)
	if !ok {
		return errors.New("gestion des réseaux Docker indisponible")
	}
	if err := ensureServiceNetwork(ctx, n, serviceNetwork(definition), state.ID, "service-mosquitto-network"); err != nil {
		return err
	}
	existing := map[string]docker.Container{}
	if exists {
		existing[MosquittoName] = current
	}
	plan := ServicePlan{Definition: mosquittoDefinition(definition, target)}
	// Host-network listeners cannot be probed while the old broker owns them.
	// The complete replacement is already durable. Stop it briefly and restore
	// it if any requested binding is unavailable, before removing its container.
	wasRunning := exists && current.HostConfig.NetworkMode == "host" && current.State.Running
	if wasRunning {
		if err := e.Stop(ctx, current.ID); err != nil {
			return err
		}
	}
	if err := m.checkServicePorts(plan, existing); err != nil {
		if wasRunning {
			if restoreErr := e.Start(ctx, current.ID); restoreErr != nil {
				return errors.Join(err, errors.New("ancien broker arrêté ; son redémarrage a échoué"), restoreErr)
			}
		}
		return err
	}
	return nil
}

// A listener bound to the old host loopback would remain unreachable through
// Docker port publishing. Refuse that migration before interrupting the broker.
func checkMQTTBridgeConfig(root string) error {
	r, err := os.OpenRoot(filepath.Join(root, "plugins/mqtt2/data"))
	if err != nil {
		return errors.New("configuration MQTT2 inaccessible")
	}
	defer r.Close()
	f, info, err := openRegular(r, "mosquitto.conf")
	if err != nil {
		return errors.New("configuration MQTT2 inaccessible")
	}
	defer f.Close()
	if info.Size() > 1<<20 {
		return errors.New("configuration MQTT2 trop volumineuse")
	}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		address := ""
		if fields[0] == "listener" && len(fields) > 2 && !strings.HasPrefix(fields[2], "#") {
			address = fields[2]
		}
		if fields[0] == "bind_address" && len(fields) > 1 {
			address = fields[1]
		}
		if address != "" && address != "0.0.0.0" && address != "::" {
			return errors.New("MQTT2 : les listeners doivent écouter sur toutes les interfaces du conteneur avant de publier des ports")
		}
	}
	if scanner.Err() != nil {
		return errors.New("lecture de la configuration MQTT2 impossible")
	}
	return nil
}
