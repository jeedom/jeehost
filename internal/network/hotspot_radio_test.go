package network

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

// wlan1 and wlan3 are virtual siblings; wlan2 is a separate adapter. wlan3
// starts unmanaged and must remain so after stopping or rolling back the AP.
func addSharedRadio(t *testing.T, m *Manager, calls *[]string) map[string]int {
	t.Helper()
	states := map[string]int{"wlan1": 30, "wlan2": 30, "wlan3": 10}
	for _, name := range []string{"wlan0", "wlan1", "wlan2", "wlan3"} {
		for _, dir := range []string{"device", "wireless"} {
			if err := os.MkdirAll(m.path("/sys/class/net/"+name+"/"+dir), 0700); err != nil {
				t.Fatal(err)
			}
		}
		radio := m.path("/sys/devices/wifi/phy0")
		if name == "wlan2" {
			radio = m.path("/sys/devices/usb/phy1")
		}
		if err := os.MkdirAll(radio, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(radio, m.path("/sys/class/net/"+name+"/phy80211")); err != nil {
			t.Fatal(err)
		}
	}
	run := m.Run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		if strings.Contains(line, "--fields GENERAL.STATE device show") {
			dev := args[len(args)-1]
			if state, ok := states[dev]; ok {
				*calls = append(*calls, line)
				return "GENERAL.STATE:" + strconv.Itoa(state), nil
			}
		}
		if strings.Contains(line, " device set ") {
			*calls = append(*calls, line)
			dev, flag := args[len(args)-3], args[len(args)-1]
			if _, ok := states[dev]; !ok || dev == "wlan2" {
				t.Fatalf("unrelated interface changed: %s", line)
			}
			states[dev] = 30
			if flag == "no" {
				states[dev] = 10
			}
			return "", nil
		}
		return run(ctx, name, args...)
	}
	return states
}

func TestHotspotQuietsOnlySharedRadioBeforeActivationAndRestoresOnRollback(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	states := addSharedRadio(t, m, calls)
	r := Request{Interface: "wlan0", Action: "hotspot", SSID: "Jeehost", Password: "private-password"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	p, apply, err := m.prepare(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if p.HotspotRadio == nil || p.HotspotRadio.After == nil || len(p.HotspotRadio.After.Devices) != 2 {
		t.Fatal("missing radio undo", p.HotspotRadio)
	}
	if states["wlan1"] != 30 {
		t.Fatal("read-only preparation changed the radio")
	}
	if err = m.save(p); err != nil {
		t.Fatal(err)
	}
	if restored, err := m.load(); err != nil || !reflect.DeepEqual(restored.HotspotRadio, p.HotspotRadio) {
		t.Fatal("radio undo cannot survive a restart", restored, err)
	}
	if err = apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*calls, "\n")
	quiet, up := strings.Index(all, "device set wlan1 managed no"), strings.Index(all, "connection up uuid "+p.ID)
	if quiet < 0 || up < quiet || strings.Contains(all, "radio wifi off") || !strings.Contains(all, "general reload conf") {
		t.Fatal("radio was not isolated before AP activation", all)
	}
	config, err := os.ReadFile(m.path(hotspotRadioConfig))
	if err != nil || !strings.Contains(string(config), "interface-name:wlan1") || strings.Contains(string(config), "wlan0") || strings.Contains(string(config), "wlan2") {
		t.Fatal("incorrect boot policy", string(config), err)
	}
	if states["wlan1"] != 10 || states["wlan2"] != 30 || states["wlan3"] != 10 {
		t.Fatal(states)
	}
	if err = m.undo(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if states["wlan1"] != 30 || states["wlan2"] != 30 || states["wlan3"] != 10 {
		t.Fatal("original management flags lost", states)
	}
	if _, err := os.Stat(m.path(hotspotRadioConfig)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("radio policy retained after rollback", err)
	}
	if _, err := os.Stat(m.hotspotRadioPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("radio recovery record retained", err)
	}
}

func TestHotspotRadioStopRollbackAndRepeatedEditsPreserveOriginalFlags(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	states := addSharedRadio(t, m, calls)
	c, err := m.prepareHotspotRadio(context.Background(), "wlan0", oldUUID)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.changeHotspotRadio(context.Background(), c, false); err != nil {
		t.Fatal(err)
	}
	edit, err := m.prepareHotspotRadio(context.Background(), "wlan0", wifiUUID)
	if err != nil || !edit.After.Devices[0].Managed {
		t.Fatal("editing captured the suppressed state as the original", edit, err)
	}
	if err = m.changeHotspotRadio(context.Background(), edit, false); err != nil {
		t.Fatal(err)
	}
	stop, err := m.prepareHotspotRadio(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.changeHotspotRadio(context.Background(), stop, false); err != nil || states["wlan1"] != 30 {
		t.Fatal("stop did not restore the sibling", states, err)
	}
	if err = m.changeHotspotRadio(context.Background(), stop, true); err != nil || states["wlan1"] != 10 {
		t.Fatal("stop rollback did not restore isolation", states, err)
	}
	if err = m.changeHotspotRadio(context.Background(), edit, true); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.loadHotspotRadio(); s.ID != oldUUID || !s.Devices[0].Managed {
		t.Fatal("original AP isolation not restored", s)
	}
}

func TestHotspotRadioRejectsActiveSiblingAndPreservesForeignConfig(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	states := addSharedRadio(t, m, calls)
	states["wlan1"] = 100
	if _, err := m.prepareHotspotRadio(context.Background(), "wlan0", oldUUID); err == nil {
		t.Fatal("active sibling accepted")
	}
	states["wlan1"] = 30
	c, err := m.prepareHotspotRadio(context.Background(), "wlan0", oldUUID)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, m, hotspotRadioConfig, "# Administrator configuration\n")
	if err = m.changeHotspotRadio(context.Background(), c, false); err == nil {
		t.Fatal("foreign config overwritten")
	}
	if got := m.read(hotspotRadioConfig); got != "# Administrator configuration" {
		t.Fatal(got)
	}
	if states["wlan1"] != 30 {
		t.Fatal("host changed despite config conflict")
	}
}

func TestHotspotRadioRepairsInterruptedWritesAndAdoptsExistingHotspots(t *testing.T) {
	m, calls := existingHotspotFixture(t)
	states := addSharedRadio(t, m, calls)
	c, err := m.prepareHotspotRadio(context.Background(), "wlan0", wifiUUID)
	if err != nil {
		t.Fatal(err)
	}
	// Crash after saving the desired state, before writing the NM policy.
	if err = atomicfile.WriteJSON(m.hotspotRadioPath(), c.After); err != nil {
		t.Fatal(err)
	}
	m.ReconcileHotspotRadio(context.Background())
	m.Tasks.Wait()
	if states["wlan1"] != 10 || states["wlan3"] != 10 {
		t.Fatal("interrupted setup not repaired", states)
	}
	items, err := m.Tasks.List()
	if err != nil || len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items, err)
	}
	m.ReconcileHotspotRadio(context.Background())
	m.Tasks.Wait()
	if items, _ := m.Tasks.List(); len(items) != 1 {
		t.Fatal("healthy monitor creates repeated tasks", items)
	}
	// Runtime flags can be overridden by a restarted NM or a local command.
	states["wlan1"] = 30
	m.ReconcileHotspotRadio(context.Background())
	m.Tasks.Wait()
	if states["wlan1"] != 10 {
		t.Fatal("runtime isolation not repaired")
	}
	s, err := m.loadHotspotRadio()
	if err != nil || !s.Devices[0].Managed {
		t.Fatal("repair lost the original state", s, err)
	}
}

func TestHotspotRadioDoesNotRestoreReplacementHardware(t *testing.T) {
	m, calls, _, _ := hotspotFixture(t)
	states := addSharedRadio(t, m, calls)
	c, err := m.prepareHotspotRadio(context.Background(), "wlan0", oldUUID)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.changeHotspotRadio(context.Background(), c, false); err != nil {
		t.Fatal(err)
	}
	link := m.path("/sys/class/net/wlan1/phy80211")
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(m.path("/sys/devices/usb/phy1"), link); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err = m.changeHotspotRadio(context.Background(), c, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(*calls, "\n"), "device set wlan1") || states["wlan1"] != 10 {
		t.Fatal("replacement device modified", *calls)
	}
}
