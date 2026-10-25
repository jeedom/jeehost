package network

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// busctl's typed JSON format (systemd 247+, including Debian 11).
func appliedPriorityReply(uuid string, p uplinkPriorities) string {
	return fmt.Sprintf(`{"type":"a{sa{sv}}t","data":[{"connection":{"uuid":{"type":"s","data":%q}},"ipv4":{"route-metric":{"type":"x","data":%d},"dns-priority":{"type":"i","data":%d}},"ipv6":{"route-metric":{"type":"x","data":%d},"dns-priority":{"type":"i","data":%d}}},1]}`, uuid, p.IPv4Metric, p.IPv4DNS, p.IPv6Metric, p.IPv6DNS)
}

func TestPriorityReadsAppliedSettingsAfterRestartAndExternalChanges(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		metric     int
		priorities uplinkPriorities
	}{
		{"already-correct", 100, uplinkPriorities{100, 100, 100, 100}},
		{"actual-route", 500, uplinkPriorities{100, 100, 100, 100}},
		{"ipv4-metric", 100, uplinkPriorities{500, 100, 100, 100}},
		{"ipv6-metric", 100, uplinkPriorities{100, 500, 100, 100}},
		{"ipv4-dns", 100, uplinkPriorities{100, 100, 0, 100}},
		{"ipv6-dns", 100, uplinkPriorities{100, 100, 100, 0}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			m, _ := fixture(t)
			for _, name := range []string{"all", "eth0"} {
				writeFixture(t, m, "/proc/sys/net/ipv4/conf/"+name+"/rp_filter", "2")
			}
			metric, priorities, writes := scenario.metric, scenario.priorities, 0
			unreadable := false
			m.Probe = func(context.Context, string, []string) bool { return true }
			m.Run = func(_ context.Context, name string, args ...string) (string, error) {
				line := strings.Join(args, " ")
				switch {
				case name == "busctl":
					if unreadable {
						return "", errors.New("NetworkManager unavailable")
					}
					if !strings.Contains(line, "GetAppliedConnection u 0") {
						t.Fatal("unexpected D-Bus operation", args)
					}
					return appliedPriorityReply(oldUUID, priorities), nil
				case name == "ip":
					return fmt.Sprintf(`[{"metric":%d}]`, metric), nil
				case strings.Contains(line, "device show eth0"):
					return "GENERAL.STATE:100 (connected)\nGENERAL.TYPE:ethernet\nGENERAL.CON-UUID:" + oldUUID + "\nGENERAL.CON-PATH:/active/1\nGENERAL.DBUS-PATH:/org/freedesktop/NetworkManager/Devices/1", nil
				case strings.Contains(line, "--fields ipv4.method,"):
					// Saved settings deliberately disagree with runtime settings.
					return profileReply(args[8], map[string]string{"ipv4.method": "auto", "ipv4.route-metric": "999", "ipv4.dns-priority": "999"}), nil
				case strings.Contains(line, "device modify eth0"):
					writes++
					metric, priorities = 100, uplinkPriorities{100, 100, 100, 100}
					return "", nil
				default:
					t.Fatal("unexpected command", name, args)
					return "", nil
				}
			}
			tick := func() {
				t.Helper()
				m.TickUplinks(context.Background())
				m.Tasks.Wait()
				if r := m.PriorityStatus(); r.Error != "" || !r.Online || r.Selected != "eth0" {
					t.Fatal(r)
				}
			}
			tick()
			want := 1
			if scenario.name == "already-correct" {
				want = 0
			}
			// Recreate the controller as a service restart does: no cached state.
			restarted := New(m.Tasks)
			restarted.Root, restarted.Run, restarted.Probe = m.Root, m.Run, m.Probe
			m = restarted
			tick()
			if history, err := m.Tasks.List(); err != nil || len(history) != want || writes != want {
				t.Fatal("restart rewrote correct priorities", writes, history, err)
			}
			// A DNS-only runtime edit must still be repaired without a reconnect.
			priorities.IPv6DNS = 0
			tick()
			tick()
			if history, err := m.Tasks.List(); err != nil || len(history) != want+1 || writes != want+1 {
				t.Fatal("external DNS edit was ignored or repeatedly applied", writes, history, err)
			}
			unreadable = true
			m.TickUplinks(context.Background())
			m.Tasks.Wait()
			if _, err := m.PrimaryInternet(context.Background()); err == nil {
				t.Fatal("failed runtime read allowed a cellular decision")
			}
			if history, err := m.Tasks.List(); err != nil || len(history) != want+1 || writes != want+1 {
				t.Fatal("failed runtime read created a mutation", writes, history, err)
			}
			unreadable = false
			tick()
		})
	}
}

func TestAppliedPrioritiesRejectsIncompleteOrUnrelatedReplies(t *testing.T) {
	valid := appliedPriorityReply(oldUUID, uplinkPriorities{100, 100, 100, 100})
	for _, reply := range []string{
		"not JSON",
		`{"type":"a{sa{sv}}t","data":[]}`,
		strings.Replace(valid, oldUUID, "22222222-2222-4222-8222-222222222222", 1),
		strings.Replace(valid, `"data":100`, `"data":null`, 1),
		strings.Replace(valid, `"type":"x"`, `"type":"s"`, 1),
		strings.Replace(valid, `"data":100`, `"data":"100"`, 1),
	} {
		m, _ := fixture(t)
		m.Run = func(context.Context, string, ...string) (string, error) { return reply, nil }
		if _, err := m.appliedPriorities(context.Background(), "/org/freedesktop/NetworkManager/Devices/1", oldUUID); err == nil || strings.Contains(err.Error(), reply) {
			t.Fatal("unreadable applied settings accepted or leaked", err)
		}
	}
	m, _ := fixture(t)
	m.Run = func(context.Context, string, ...string) (string, error) {
		return `{"type":"a{sa{sv}}t","data":[{"connection":{"uuid":{"type":"s","data":"` + oldUUID + `"}},"ipv4":{},"ipv6":{}},1]}`, nil
	}
	if p, err := m.appliedPriorities(context.Background(), "/org/freedesktop/NetworkManager/Devices/1", oldUUID); err != nil || p.matches(100) {
		t.Fatal("omitted defaults mistaken for applied priorities", p, err)
	}
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "", errors.New("private command output")
	}
	if _, err := m.appliedPriorities(context.Background(), "/org/freedesktop/NetworkManager/Devices/1", oldUUID); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("D-Bus failure hidden or leaked", err)
	}
}
