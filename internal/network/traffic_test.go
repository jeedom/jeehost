package network

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func trafficCounters(t *testing.T, m *Manager, received, transmitted uint64, index string) {
	t.Helper()
	writeFixture(t, m, "/proc/net/dev", fmt.Sprintf("Inter-| Receive | Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed\n eth0: %d 1 0 0 0 0 0 0 %d 2 0 0 0 0 0 0\n", received, transmitted))
	writeFixture(t, m, "/sys/class/net/eth0/ifindex", index)
}

func TestTrafficRatesUseCounterDeltasAndPreserveReports(t *testing.T) {
	m, _ := fixture(t)
	m.Run = func(context.Context, string, ...string) (string, error) {
		t.Fatal("traffic sampling must not launch a command")
		return "", nil
	}
	report := Report{Interfaces: []Interface{{Name: "eth0", Connected: true}}}
	at := time.Now()
	trafficCounters(t, m, 1000, 2000, "2")
	first := m.sampleTraffic(report, at)
	if first.Interfaces[0].Traffic != nil {
		t.Fatal("first sample fabricated a rate")
	}
	trafficCounters(t, m, 126000, 202000, "2")
	second := m.sampleTraffic(first, at.Add(10*time.Second))
	rate := second.Interfaces[0].Traffic
	if rate == nil || rate.ReceiveBytesPerSecond != 12500 || rate.TransmitBytesPerSecond != 20000 || rate.IntervalSeconds != 10 || !rate.SampledAt.Equal(at.Add(10*time.Second)) {
		t.Fatal(rate)
	}
	if first.Interfaces[0].Traffic != nil || report.Interfaces[0].Traffic != nil {
		t.Fatal("sampling mutated a previously published report")
	}
	// A rapid browser refresh preserves the shared observation window.
	trafficCounters(t, m, 226000, 302000, "2")
	rapid := m.sampleTraffic(second, at.Add(10*time.Second+100*time.Millisecond))
	if *rapid.Interfaces[0].Traffic != *rate {
		t.Fatal("rapid refresh replaced the common rate", rapid)
	}
	// Returned values cannot corrupt the sampler's history.
	rapid.Interfaces[0].Traffic.ReceiveBytesPerSecond = -1
	third := m.sampleTraffic(second, at.Add(20*time.Second))
	if third.Interfaces[0].Traffic.ReceiveBytesPerSecond != 10000 || third.Interfaces[0].Traffic.TransmitBytesPerSecond != 10000 {
		t.Fatal(third)
	}
	idle := m.sampleTraffic(third, at.Add(30*time.Second))
	if idle.Interfaces[0].Traffic == nil || idle.Interfaces[0].Traffic.ReceiveBytesPerSecond != 0 || idle.Interfaces[0].Traffic.TransmitBytesPerSecond != 0 {
		t.Fatal("known idle counters must report zero", idle)
	}
}

func TestTrafficKeepsUsableAveragesAcrossIdleAndLiveCadences(t *testing.T) {
	m, _ := fixture(t)
	report := Report{Interfaces: []Interface{{Name: "eth0", Connected: true}}}
	at := time.Now()
	trafficCounters(t, m, 1000, 2000, "2")
	report = m.sampleTraffic(report, at)
	for sample := 1; sample <= 12; sample++ {
		trafficCounters(t, m, 1000+uint64(sample)*300000, 2000+uint64(sample)*600000, "2")
		report = m.sampleTraffic(report, at.Add(time.Duration(sample)*5*time.Minute))
		rate := report.Interfaces[0].Traffic
		if rate == nil || rate.ReceiveBytesPerSecond != 1000 || rate.TransmitBytesPerSecond != 2000 || rate.IntervalSeconds != 300 {
			t.Fatal("idle collection lost its baseline or averaging interval", sample, rate)
		}
	}
	trafficCounters(t, m, 3616000, 7232000, "2")
	report = m.sampleTraffic(report, at.Add(time.Hour+15*time.Second))
	rate := report.Interfaces[0].Traffic
	if rate == nil || rate.ReceiveBytesPerSecond != 1000 || rate.TransmitBytesPerSecond != 2000 || rate.IntervalSeconds != 15 {
		t.Fatal("returning to live collection lost the baseline", rate)
	}
}

func TestTrafficResetsAndFailuresNeverReuseOldRates(t *testing.T) {
	for _, change := range []string{"counter-reset", "replacement", "missing", "malformed", "stale", "clock", "disconnected", "removed", "invalid-index"} {
		t.Run(change, func(t *testing.T) {
			m, _ := fixture(t)
			report := Report{Interfaces: []Interface{{Name: "eth0", Connected: true}}}
			at := time.Now()
			trafficCounters(t, m, 100, 100, "2")
			m.sampleTraffic(report, at)
			trafficCounters(t, m, 200, 300, "2")
			report = m.sampleTraffic(report, at.Add(10*time.Second))
			if report.Interfaces[0].Traffic == nil {
				t.Fatal("missing initial rate")
			}
			next := at.Add(20 * time.Second)
			switch change {
			case "counter-reset":
				trafficCounters(t, m, 1, 400, "2")
			case "replacement":
				trafficCounters(t, m, 300, 400, "3")
			case "missing":
				if err := os.Remove(m.path("/proc/net/dev")); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				writeFixture(t, m, "/proc/net/dev", "eth0: 100 0 0\n")
			case "stale":
				next = at.Add(trafficLifetime + 11*time.Second)
			case "clock":
				next = at
			case "disconnected":
				report.Interfaces[0].Connected = false
			case "removed":
				report.Interfaces = nil
			case "invalid-index":
				writeFixture(t, m, "/sys/class/net/eth0/ifindex", "invalid")
			}
			result := m.sampleTraffic(report, next)
			if len(result.Interfaces) > 0 && result.Interfaces[0].Traffic != nil {
				t.Fatal("old rate or false zero survived invalid observation", result)
			}
			if (change == "removed" || change == "disconnected" || change == "missing" || change == "malformed" || change == "invalid-index") && len(m.traffic) != 0 {
				t.Fatal("unusable device retained in history")
			}
		})
	}
}

func TestTrafficParsingAndConcurrentRefresh(t *testing.T) {
	for _, counters := range []string{"invalid 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0", "-1 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0", "18446744073709551616 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0", "1 0 0 0 0 0 0 0 invalid 0 0 0 0 0 0 0"} {
		if len(parseTraffic("eth0: "+counters, map[string]bool{"eth0": true})) != 0 {
			t.Fatal("invalid counter accepted", counters)
		}
	}
	m, _ := fixture(t)
	trafficCounters(t, m, 100, 200, "2")
	report := Report{Interfaces: []Interface{{Name: "eth0", Connected: true}, {Name: "../eth0", Connected: true}}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				result := m.SampleTraffic(report)
				if len(result.Interfaces) != 2 || result.Interfaces[1].Traffic != nil {
					t.Error(result)
				}
			}
		})
	}
	wg.Wait()
	if len(m.traffic) != 1 {
		t.Fatal("history includes unrelated interfaces", m.traffic)
	}
	if got := parseTraffic("eth0: 1 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0\nlo: "+strings.Repeat("0 ", 16), map[string]bool{"eth0": true}); len(got) != 1 || got["eth0"].received != 1 || got["eth0"].transmitted != 5 {
		t.Fatal(got)
	}
}
