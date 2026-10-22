package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jeedom/jeego/internal/buildinfo"
	"github.com/jeedom/jeego/internal/update"
)

func TestUpdateChannelIsSharedAndRemembered(t *testing.T) {
	state, runtime := t.TempDir(), t.TempDir()
	for _, tc := range []struct {
		name string
		want update.Channel
	}{
		{"", update.Stable}, {"beta", update.Beta}, {"", update.Beta}, {"stable", update.Stable}, {"", update.Stable},
	} {
		if got, err := selectUpdateChannel(state, runtime, tc.name); err != nil || got != tc.want {
			t.Fatal(tc, got, err)
		}
	}
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"update", "--check", "--channel", "nightly"}, &out, &stderr); err == nil || !strings.Contains(err.Error(), "stable ou beta") {
		t.Fatal("invalid CLI channel accepted", err)
	}
	if err := Run(context.Background(), []string{"update", "--help"}, &out, &stderr); err != nil || !strings.Contains(stderr.String(), "-channel") {
		t.Fatal("channel flag missing from help", stderr.String(), err)
	}
}

func TestCommandsAndUnimplementedActions(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"--version"}, {"run", "--help"}, {"install", "full", "--help"}, {"start", "--help"}, {"stop", "--help"}, {"restart", "--help"}, {"retry", "--help"}, {"mode", "manual", "--help"}, {"docker", "start", "--help"}} {
		var out, errout bytes.Buffer
		if err := Run(context.Background(), args, &out, &errout); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range [][]string{{"reset"}, {"mode"}, {"mode", "invalid"}, {"docker", "restart"}, {"start", "unexpected"}, {"run", "unexpected"}, {"diagnostic", "--bad-option"}} {
		var out, errout bytes.Buffer
		if err := Run(context.Background(), args, &out, &errout); err == nil {
			t.Fatal("unimplemented command accepted", args)
		}
	}
	var out, errout bytes.Buffer
	if err := Run(context.Background(), []string{"--version"}, &out, &errout); err != nil || !strings.HasPrefix(out.String(), "jeego "+buildinfo.Version+" (") {
		t.Fatal(out.String(), err)
	}
}

func TestMaintenanceCLIRequiresExplicitConfirmation(t *testing.T) {
	for _, args := range [][]string{{"image"}, {"host", "invalid"}, {"image", "update"}, {"host", "update"}, {"host", "update", "--force", "--yes"}, {"image", "check", "--force"}} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), args, &out, &stderr); err == nil {
			t.Fatal("invalid maintenance command accepted", args)
		}
	}
	for _, args := range [][]string{{"image", "check", "--help"}, {"image", "update", "--help"}, {"host", "check", "--help"}, {"host", "update", "--help"}} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), args, &out, &stderr); err != nil {
			t.Fatal(args, err)
		}
	}
}

func TestResetCLIRequiresTypedConfirmation(t *testing.T) {
	for _, args := range [][]string{{"reset"}, {"reset", "--yes"}, {"reset", "--confirm", "reset"}, {"reset", "--confirm", "RESET", "--resume"}, {"reset", "extra"}} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), args, &out, &stderr); err == nil {
			t.Fatal("unconfirmed reset accepted", args)
		}
	}
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"reset", "--help"}, &out, &stderr); err != nil || !strings.Contains(stderr.String(), "RESET") || !strings.Contains(stderr.String(), "-resume") {
		t.Fatal("reset help incomplete", err, stderr.String())
	}
}

func TestAPICommandsRequireConfirmation(t *testing.T) {
	for _, args := range [][]string{{"api"}, {"api", "unknown"}, {"api", "enable"}, {"api", "rotate"}, {"api", "rotate", "unexpected", "--yes"}} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), args, &out, &stderr); err == nil {
			t.Fatal("invalid API command accepted", args)
		}
	}
	for _, action := range []string{"enable", "rotate"} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"api", action, "--help"}, &out, &stderr); err != nil || !strings.Contains(stderr.String(), "-yes") {
			t.Fatal("API command help unavailable", err)
		}
	}
}
