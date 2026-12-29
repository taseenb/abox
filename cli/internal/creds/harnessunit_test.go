package creds

import (
	"context"
	"github.com/taseenb/abox/cli/internal/box"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A provider's new key restarts the harness's own unit; only a port-serving harness is waited on.
func TestANewKeyRestartsTheHarnessesOwnUnit(t *testing.T) {
	for _, c := range []struct {
		h    clitest.HarnessFixture
		unit string
		port bool
	}{
		{clitest.ReleaseHarness("opencode"), "abox-opencode.service", true},
		{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service", false},
		{clitest.StubH, "abox-stubharness-agent.service", false},
	} {
		root := t.TempDir()
		clitest.ActiveHarness(t, root, c.h, c.unit)
		if err := os.WriteFile(filepath.Join(root, "etc", "systemd", "system", "abox-agentd.service"), []byte("[Unit]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// the port asked live and never answering: a wait is a warning
		h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_TEST_SERVER_LIVE": "1", "ABOX_SERVER_READY_TIMEOUT": "0"})
		h.Runner.On("systemctl")
		e := &h.Env.Env
		p, err := e.BoxPaths(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		w := newWorld(context.Background(), e, p)
		w.restartForKey("anthropic")
		calls := strings.Join(h.Runner.Calls(), "\n")
		if !strings.Contains(calls, "systemctl restart "+c.unit) || !strings.Contains(calls, "systemctl restart abox-agentd.service") {
			t.Errorf("%s: calls\n%s", c.h.ID, calls)
		}
		if c.unit != "abox-opencode.service" && strings.Contains(calls, "abox-opencode.service") {
			t.Errorf("%s: OpenCode's unit named:\n%s", c.h.ID, calls)
		}
		if waited := strings.Contains(h.Err.String(), "is not listening on port"); waited != c.port {
			t.Errorf("%s: waited on the port %v: %s", c.h.ID, waited, h.Err.String())
		}
	}
}

// `provider login` checks the provider against the active harness's catalog export.
func TestProviderLoginFollowsTheActiveHarnesssCatalog(t *testing.T) {
	root := t.TempDir()
	clitest.ActiveHarness(t, root, clitest.ReleaseHarness("claude-code"), "abox-claude-code.service")
	main := filepath.Join(root, "opt", "abox", "extensions", "claude-code", "main.ts")
	if err := os.MkdirAll(filepath.Dir(main), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte("export const catalog = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	h.Runner.OnCmd(func(c sys.Cmd) bool { return slices.Contains(c.Args, "catalog") }).
		Prints(`{"result":{"providers":[{"id":"anthropic","name":"Anthropic","key":{"env":["ANTHROPIC_API_KEY"],"sealed":false},"custom":false}],"models":[],"next":null}}` + "\n")
	e := &h.Env.Env
	p, err := e.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(context.Background(), e, p)
	if !box.CatalogKnows(w.ab.Cat, "anthropic") {
		t.Fatalf("claude-code's catalog does not know anthropic (calls %v)", h.Runner.Calls())
	}
	if err := w.login("deepseek", loginOptions{}); err == nil || !strings.Contains(err.Error(), "unknown provider 'deepseek'") ||
		strings.Contains(err.Error(), "OpenCode") {
		t.Errorf("deepseek: %v", err)
	}
}
