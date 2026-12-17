package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/provision"
	"github.com/jeedom/jeehost/internal/tasks"
)

// This test installs packages and creates/deletes data only in a disposable,
// privileged CI guest. Never set its gate on a normal developer/production host.
func TestSystemdFullInstall(t *testing.T) {
	if os.Getenv("JEEHOST_SYSTEMD_DEPLOY_TEST") != "1" {
		t.Skip("requires disposable Debian/systemd guest")
	}
	if os.Geteuid() != 0 || os.Getenv("JEEHOST_DEPLOY_FIXTURES") != "/opt/jeehost-deploy-fixtures" {
		t.Fatal("unexpected test environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Minute)
	defer cancel()
	command := func(name string, args ...string) string {
		t.Helper()
		out, e := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%s %v: %v: %s", name, args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	installer := provision.Default()
	installer.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		b, e := provision.Command(ctx, name, args...)
		if e != nil {
			t.Logf("%s: %s", name, b)
		}
		return b, e
	}
	if e := installer.Ensure(ctx, func(s string) error { t.Log(s); return nil }); e != nil {
		t.Fatal(e)
	}
	t.Log("Docker version:", command("docker", "version", "--format", "{{.Server.Version}} / API {{.Server.APIVersion}}"))
	command("docker", "load", "-i", "/opt/jeehost-deploy-fixtures/fixture.tar")
	command("docker", "run", "-d", "--name", "jeehost-test-registry", "-p", "127.0.0.1:5000:5000", "registry:2.8.3")
	defer func() { _ = exec.Command("docker", "rm", "-f", "jeehost-test-registry").Run() }()
	ref := "localhost:5000/jeehost/fixture:0.2.0"
	command("docker", "tag", "jeehost-deploy-fixture:ci", ref)
	var pushOut []byte
	var pushErr error
	for range 30 {
		pushOut, pushErr = exec.CommandContext(ctx, "docker", "push", ref).CombinedOutput()
		if pushErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if pushErr != nil {
		t.Fatalf("push fixture: %v: %s", pushErr, pushOut)
	}
	command("docker", "image", "rm", ref, "jeehost-deploy-fixture:ci")
	cleanup := func() {
		t.Helper()
		command("docker", "rm", "-f", ContainerName)
		command("docker", "volume", "rm", HTMLVolume, SQLVolume)
		if e := os.Remove(config.DefaultStateDir + "/deployment.json"); e != nil {
			t.Fatal(e)
		}
		if e := os.Remove(SettingsPath); e != nil {
			t.Fatal(e)
		}
	}
	// A conflicting name must be rejected before any adoption, then remain intact.
	command("docker", "volume", "create", HTMLVolume)
	if out, e := exec.CommandContext(ctx, "/usr/local/bin/jeehost", "install", "full", "--image", ref).CombinedOutput(); e == nil || !bytes.Contains(out, []byte("étranger")) {
		t.Fatalf("foreign volume: %v: %s", e, out)
	}
	command("docker", "volume", "inspect", HTMLVolume)
	command("docker", "volume", "rm", HTMLVolume)
	command("/usr/local/bin/jeehost", "install", "full", "--image", ref)
	m := New(tasks.New(config.DefaultStateDir, config.DefaultRuntimeDir), "")
	state, e := LoadState(m.StatePath)
	if e != nil || state.Phase != "ready" {
		t.Fatal(state, e)
	}
	command("docker", "exec", ContainerName, "sh", "-c", "printf html-preserved > /var/www/html/persistence; printf sql-preserved > /var/lib/mysql/persistence")
	command("/usr/local/bin/jeehost", "install", "full")
	again, e := LoadState(m.StatePath)
	if e != nil || again.ID != state.ID || again.ContainerID != state.ContainerID || again.PinnedImage != state.PinnedImage {
		t.Fatal("duplicate or changed deployment", again, e)
	}
	command("docker", "stop", "--time", "90", ContainerName)
	// Reuse the same path through the real web API, then drop the connection.
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/run/jeehost/control.sock")
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 3 * time.Second, Transport: transport}
	get := func(path string, dest any) error {
		r, e := client.Get("http://localhost" + path)
		if e != nil {
			return e
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			return fmt.Errorf("HTTP %d", r.StatusCode)
		}
		return json.NewDecoder(r.Body).Decode(dest)
	}
	var session struct {
		Token string `json:"csrf_token"`
	}
	if e = get("/api/v1/session", &session); e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost/api/v1/install/full", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Jeehost-CSRF", session.Token)
	response, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	var task tasks.Task
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 202 || json.Unmarshal(body, &task) != nil {
		t.Fatalf("web install HTTP %d: %s", response.StatusCode, body)
	}
	client.CloseIdleConnections()
	deadline := time.Now().Add(45 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		items, e := m.Tasks.List()
		if e != nil {
			t.Fatal(e)
		}
		done := false
		for _, item := range items {
			if item.ID == task.ID && item.Status != "running" {
				if item.Status != "succeeded" {
					t.Fatal(item)
				}
				done = true
			}
		}
		if done {
			completed = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !completed {
		t.Fatal("web installation did not finish")
	}
	if report := m.Observe(ctx); report.Health != "healthy" {
		t.Fatal(report)
	}
	if command("docker", "exec", ContainerName, "cat", "/var/www/html/persistence") != "html-preserved" || command("docker", "exec", ContainerName, "cat", "/var/lib/mysql/persistence") != "sql-preserved" {
		t.Fatal("persistence lost")
	}
	// Keep this real-engine qualification opt-in with the existing Debian suite.
	command("/usr/local/bin/jeehost", "mode", "manual")
	command("/usr/local/bin/jeehost", "stop")
	command("systemctl", "restart", "jeehost.service")
	stopped, e := LoadState(m.StatePath)
	if e != nil || stopped.Mode != "manual" || stopped.Desired != "stopped" {
		t.Fatal(stopped, e)
	}
	if command("docker", "inspect", "--format", "{{.State.Running}}/{{.HostConfig.RestartPolicy.Name}}", ContainerName) != "false/no" {
		t.Fatal("manual stop not respected after manager restart")
	}
	command("/usr/local/bin/jeehost", "mode", "maintenance")
	command("/usr/local/bin/jeehost", "mode", "resume")
	command("/usr/local/bin/jeehost", "mode", "auto")
	if command("docker", "inspect", "--format", "{{.State.Running}}/{{.HostConfig.RestartPolicy.Name}}", ContainerName) != "false/no" {
		t.Fatal("auto mode undid voluntary stop")
	}
	command("/usr/local/bin/jeehost", "start")
	command("/usr/local/bin/jeehost", "restart")
	if command("docker", "inspect", "--format", "{{.State.Running}}/{{.HostConfig.RestartPolicy.Name}}/{{.HostConfig.RestartPolicy.MaximumRetryCount}}", ContainerName) != "true/on-failure/3" {
		t.Fatal("auto restart policy inconsistent")
	}
	if command("docker", "exec", ContainerName, "cat", "/var/lib/mysql/persistence") != "sql-preserved" {
		t.Fatal("data lost during lifecycle actions")
	}
	cleanup()
	if runtime.GOARCH != "amd64" {
		t.Log("Real Jeedom image ARM64 qualification blocked: public 4.6.2 manifest currently amd64 only")
		return
	}
	// Public Jeedom image: actual initialization and persistence of HTML and SQL.
	command("/usr/local/bin/jeehost", "install", "full", "--image", DefaultImage)
	first, e := LoadState(m.StatePath)
	if e != nil || first.Phase != "ready" {
		t.Fatal(first, e)
	}
	t.Log("Qualified public image:", first.PinnedImage, "/", first.ImageID)
	php := `require '/var/www/html/core/config/common.config.php'; $d=$CONFIG['db']; $dsn=isset($d['socket'])?'mysql:unix_socket='.$d['socket']:'mysql:host='.$d['host'].';port='.$d['port']; $p=new PDO($dsn.';dbname='.$d['dbname'],$d['username'],$d['password'],[PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]); `
	command("docker", "exec", ContainerName, "php", "-r", php+`$p->exec("INSERT INTO config(plugin,`+"`key`"+`,value) VALUES('core','jeehost_ci_persistence','kept')");`)
	command("docker", "exec", ContainerName, "sh", "-c", "printf kept > /var/www/html/data/jeehost-ci-persistence")
	command("/usr/local/bin/jeehost", "install", "full")
	second, e := LoadState(m.StatePath)
	if e != nil || second.ContainerID != first.ContainerID || second.ImageID != first.ImageID {
		t.Fatal(second, e)
	}
	if command("docker", "exec", ContainerName, "php", "-r", php+`echo $p->query("SELECT value FROM config WHERE plugin='core' AND `+"`key`"+`='jeehost_ci_persistence'")->fetchColumn();`) != "kept" {
		t.Fatal("SQL data lost")
	}
	if command("docker", "exec", ContainerName, "cat", "/var/www/html/data/jeehost-ci-persistence") != "kept" {
		t.Fatal("HTML data lost")
	}
	cleanup()
}
