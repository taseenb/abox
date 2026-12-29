package creds_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/creds"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// noTerminalClient: box prod registered, no terminal; the box answers through the ssh stubs.
func noTerminalClient(t *testing.T) (*clitest.Harness, *cli.Registry) {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "abc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	cfg := t.TempDir()
	h := clitest.New(map[string]string{"XDG_CONFIG_HOME": cfg, "XDG_RUNTIME_DIR": short, "HOME": "/home/t", "USER": "t"})
	reg, err := remote.Load(sys.OSFS{NoSync: true}, filepath.Join(cfg, "abox", "boxes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(remote.Box{Name: "prod", Dest: "admin@box.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	client.Install(h.Env, remote.NewClient(remote.NewResolver(h.Env.FS, h.Env.Getenv)))
	h.Env.InTTY = false
	r := cli.NewRegistry()
	creds.Register(r)
	return h, r
}

// With the key sealed model set asks nothing, so it runs without a terminal (no ssh -t).
func TestModelSetFromAClientWithoutATerminalRunsWithoutOne(t *testing.T) {
	h, reg := noTerminalClient(t)
	h.Runner.OnCmd(func(c sys.Cmd) bool { return c.Name == "ssh" }).Prints("")
	if code := h.Run(reg, "-b", "prod", "model", "set", "default", "p/m"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.Err.String())
	}
	ran := false
	for _, c := range h.Runner.Calls() {
		words := strings.Fields(c)
		if len(words) == 0 || words[0] != "ssh" {
			continue
		}
		if slices.Contains(words, "-t") || slices.Contains(words, "-tt") {
			t.Fatalf("ssh asked for a terminal: %s", c)
		}
		ran = ran || strings.Contains(c, "model set default p/m")
	}
	if !ran {
		t.Fatalf("model set never ran on the box: %v", h.Runner.Calls())
	}
}

func TestProviderLoginFromAClientWithoutATerminalIsRefusedBeforeConnecting(t *testing.T) {
	h, reg := noTerminalClient(t)
	if code := h.Run(reg, "-b", "prod", "provider", "login", "p"); code == 0 {
		t.Fatal("ran without a terminal and without --secret-file")
	}
	if !strings.Contains(h.Err.String(), "needs a terminal") || !strings.Contains(h.Err.String(), "--secret-file PATH") {
		t.Errorf("stderr %q", h.Err.String())
	}
	for _, c := range h.Runner.Calls() {
		if strings.HasPrefix(c, "ssh ") {
			t.Fatalf("connected: %s", c)
		}
	}
}
