package network

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestConnectionWaitsForCandidateIPv4BeforeConfirmation(t *testing.T) {
	m, f := fixture(t)
	original := f.run
	var observed, release = make(chan struct{}), make(chan struct{})
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "GENERAL.STATE,GENERAL.CONNECTION,IP4.ADDRESS") {
			select {
			case <-observed:
			default:
				close(observed)
			}
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return original(ctx, name, args...)
	}
	if _, err := m.Tasks.Start(context.Background(), "network-change", m.Work(staticRequest())); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observed:
	case <-time.After(3 * time.Second):
		t.Fatal("readiness check did not start")
	}
	pending, err := m.PendingStatus()
	if err != nil || pending == nil || pending.Phase != "applying" || !pending.AppliedAt.IsZero() {
		t.Fatal(pending, err)
	}
	if err := m.Confirm(pending.ID, "", true); err == nil {
		t.Fatal("confirmation accepted before address")
	}
	close(release)
	pending = waitPending(t, m)
	if pending.ExpectedIP != "192.168.1.20" || pending.AppliedAt.IsZero() || pending.Deadline.Sub(pending.AppliedAt) < m.Timeout {
		t.Fatal("confirmation budget started before readiness", pending)
	}
	if err := m.Confirm(pending.ID, "", true); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Wait()
}

func TestConnectionReadinessRejectsOldOrUnusableAddresses(t *testing.T) {
	for _, tc := range []struct{ name, state, profile, address string }{
		{"old-profile", "100 (connected)", "old-profile", "192.168.1.20/24"},
		{"activating", "70 (connecting)", "candidate", "192.168.1.20/24"},
		{"missing-address", "100 (connected)", "candidate", ""},
		{"link-local", "100 (connected)", "candidate", "169.254.12.3/16"},
		{"wrong-static", "100 (connected)", "candidate", "192.168.1.10/24"},
		{"ipv6-only", "100 (connected)", "candidate", "2001:db8::1/64"},
		{"invalid-state", "1000", "candidate", "192.168.1.20/24"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fixture(t)
			m.ConnectionReadyTimeout = time.Millisecond
			m.Run = func(context.Context, string, ...string) (string, error) {
				return "GENERAL.STATE:" + tc.state + "\nGENERAL.CONNECTION:" + tc.profile + "\nIP4.ADDRESS[1]:" + tc.address, nil
			}
			_, err := m.waitConnection(context.Background(), &Pending{Interface: "eth0", Candidate: "candidate", ExpectedIP: "192.168.1.20"})
			var public *applicationError
			if !errors.As(err, &public) {
				t.Fatal("unready connection accepted", err)
			}
		})
	}
}

func TestConnectionReadinessFailureRollsBackWithoutConfirmation(t *testing.T) {
	m, f := fixture(t)
	m.ConnectionReadyTimeout = time.Millisecond
	original := f.run
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "GENERAL.STATE,GENERAL.CONNECTION,IP4.ADDRESS") {
			return "", errors.New("private output must not escape")
		}
		return original(ctx, name, args...)
	}
	_, err := m.Tasks.Run(context.Background(), "network-change", m.Work(staticRequest()))
	if err == nil || !strings.Contains(err.Error(), "IPv4") || !strings.Contains(err.Error(), "rétablie") || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if p, e := m.PendingStatus(); e != nil || p != nil || f.candidate {
		t.Fatal("undo did not complete", p, e)
	}
}

func TestLegacyTransactionOmitsUnknownApplicationTime(t *testing.T) {
	change := Pending{ID: oldUUID, Interface: "eth0", Phase: "waiting"}
	data, err := json.Marshal(change.Public())
	if err != nil || strings.Contains(string(data), "applied_at") {
		t.Fatal("legacy transaction would require an unavailable observation timestamp", string(data), err)
	}
}
