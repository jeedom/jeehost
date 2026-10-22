package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestCommandsAndUnimplementedActions(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"--version"}, {"run", "--help"}, {"install", "full", "--help"}} {
		var out, errout bytes.Buffer
		if err := Run(context.Background(), args, &out, &errout); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range [][]string{{"reset"}, {"start"}, {"run", "unexpected"}, {"diagnostic", "--bad-option"}} {
		var out, errout bytes.Buffer
		if err := Run(context.Background(), args, &out, &errout); err == nil {
			t.Fatal("unimplemented command accepted", args)
		}
	}
	var out, errout bytes.Buffer
	if err := Run(context.Background(), []string{"--version"}, &out, &errout); err != nil || !strings.Contains(out.String(), "0.2.0") {
		t.Fatal(out.String(), err)
	}
}
