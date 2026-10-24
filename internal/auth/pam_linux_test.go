package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNativePAMAccountAndPolicyChecks(t *testing.T) {
	// This exercises real libpam with isolated policy files, without reading or
	// modifying an actual account password. pam_start_confdir is test-only.
	dir := t.TempDir()
	for _, tc := range []struct{ name, policy, want string }{
		{"permit", "auth required pam_permit.so\naccount required pam_permit.so\npassword required pam_permit.so\n", "ok"},
		{"deny-auth", "auth required pam_deny.so\naccount required pam_permit.so\n", "denied"},
		{"deny-account", "auth required pam_permit.so\naccount required pam_deny.so\n", "denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(tc.policy), 0600); err != nil {
				t.Fatal(err)
			}
			got := nativePAM(pamRequest{Operation: "authenticate", Current: "test-unused-secret"}, tc.name, dir)
			if got == "unavailable" && os.Geteuid() == 0 {
				status, _ := os.ReadFile("/proc/self/status")
				if bytes.Contains(status, []byte("CapEff:\t0000000000000000")) {
					t.Skip("local root sandbox has no audit capability; PAM audit returns PAM_SYSTEM_ERR (also reproduced with libpam through ctypes)")
				}
			}
			if got != tc.want {
				t.Fatalf("real PAM result = %s, want %s", got, tc.want)
			}
			if tc.name == "permit" && nativePAM(pamRequest{Operation: "password", Current: "old-unused-secret", Next: "new-unused-secret"}, tc.name, dir) != "ok" {
				t.Fatal("PAM password flow")
			}
		})
	}
}
func TestWorkerRejectsClientSelectedOperations(t *testing.T) {
	for _, input := range []string{`{"operation":"exec","current":"secret"}`, `{"operation":"authenticate","current":"secret","username":"root"}`, `{"operation":"authenticate","current":""}`, `{} {}`} {
		var out strings.Builder
		if err := RunPAM(strings.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != "denied\n" && out.String() != "unavailable\n" {
			t.Fatal("invalid request reached PAM", out.String())
		}
	}
}

func TestNativePAMConversationUsesTheProvidedPassword(t *testing.T) {
	dir := t.TempDir()
	witness := filepath.Join(dir, "witness")
	program := filepath.Join(dir, "check-password")
	script := "#!/usr/bin/python3\nimport sys,pathlib\nvalue=sys.stdin.buffer.read(512)\npathlib.Path(" + strconv.Quote(witness) + ").write_text('ok' if value.startswith(b'native-fixture-secret') else 'wrong')\n"
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("Python test witness unavailable")
	}
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "conversation"), []byte("auth required pam_exec.so quiet expose_authtok "+program+"\naccount required pam_permit.so\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got := nativePAM(pamRequest{Operation: "authenticate", Current: "native-fixture-secret"}, "conversation", dir)
	result, err := os.ReadFile(witness)
	if err != nil || string(result) != "ok" {
		t.Fatalf("PAM conversation failed: result=%q, status=%q, error=%v", result, got, err)
	}
	// An unprivileged sandbox can reject the final PAM audit record after the
	// module and callback have succeeded. The witness above still verifies the ABI.
	if got != "ok" && got != "unavailable" {
		t.Fatal("unexpected PAM result", got)
	}
}

func TestPhysicalResetDoesNotEnableLockedOrEmptyRoot(t *testing.T) {
	for _, tc := range []struct {
		shadow  string
		allowed bool
	}{
		{"root:$y$test-fixture:1:2:3\n", true},
		{"root:!$y$test-fixture:1:2:3\n", false},
		{"root:*:1:2:3\n", false},
		{"root::1:2:3\n", false},
		{"other:$y$test-fixture:1:2:3\n", false},
	} {
		if rootResetAllowed([]byte(tc.shadow)) != tc.allowed {
			t.Fatal("incorrect root reset eligibility")
		}
	}
}

func TestNativePAMPhysicalResetHonorsAccountAndPasswordPolicy(t *testing.T) {
	// Isolated pam_permit/pam_deny policies never modify a real account. The
	// recovery operation skips old-password authentication, but neither account
	// restrictions nor the password policy may be skipped.
	dir := t.TempDir()
	for _, tc := range []struct{ name, account, password, want string }{
		{"permit", "pam_permit.so", "pam_permit.so", "ok"},
		{"deny-account", "pam_deny.so", "pam_permit.so", "denied"},
		{"deny-password", "pam_permit.so", "pam_deny.so", "policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := "auth required pam_deny.so\naccount required " + tc.account + "\npassword required " + tc.password + "\n"
			if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(policy), 0600); err != nil {
				t.Fatal(err)
			}
			got := nativePAM(pamRequest{Operation: "reset", Next: "unused-reset-fixture-password"}, tc.name, dir)
			if got == "unavailable" && os.Geteuid() == 0 {
				status, _ := os.ReadFile("/proc/self/status")
				if bytes.Contains(status, []byte("CapEff:\t0000000000000000")) {
					t.Skip("local sandbox lacks PAM audit capability")
				}
			}
			if got != tc.want {
				t.Fatalf("physical recovery PAM result=%s, want=%s", got, tc.want)
			}
		})
	}
}
