package clitest

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
)

// A harness whose Getenv lost ABOX_ROOT refuses to run: the verb would read this machine's own box.
func TestAHarnessWithoutABoxRootRefusesToRun(t *testing.T) {
	h := New(nil)
	if got := h.Env.Getenv("ABOX_ROOT"); got != NoBoxRoot {
		t.Fatalf("ABOX_ROOT %q, want %q", got, NoBoxRoot)
	}
	h.Env.Getenv = func(string) string { return "" }
	defer func() {
		r := recover()
		if msg, _ := r.(string); !strings.Contains(msg, "names no ABOX_ROOT") {
			t.Fatalf("recovered %v", r)
		}
	}()
	h.Run(cli.NewRegistry(), "--help")
	t.Fatal("it ran")
}

func TestAChainedGetenvKeepsTheHarnessRoot(t *testing.T) {
	h := New(nil)
	base := h.Env.Getenv
	h.Env.Getenv = func(k string) string {
		if k == "ABOX_NON_INTERACTIVE" {
			return "1"
		}
		return base(k)
	}
	h.Run(cli.NewRegistry(), "--help")
}
