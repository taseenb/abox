package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// On every apply, a configuration that drops a harness a run is on (one waiting for a slot included) or a session of it
// has open is refused with ext remove's words and the apply's own next step; with neither, the removal is not refused.
func TestAnApplyThatDropsAHeldHarnessIsRefused(t *testing.T) {
	w := newExtWorld(t)
	writeHarnessStub(t, w.catalog)
	if err := w.e.Load(); err != nil {
		t.Fatal(err)
	}
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	cfg := w.config(`{"schema_version": 4, "harness": "opencode", "extensions": {"opencode": {}}}`)
	held := func(want string) {
		t.Helper()
		lines := w.e.Refusals(cfg)
		got := slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "ERROR: extensions.claude-code: ") })
		switch {
		case want == "" && got:
			t.Errorf("refused with nothing holding it: %q", lines)
		case want != "" && !slices.Contains(lines, "ERROR: extensions.claude-code: "+want):
			t.Errorf("refusals %q, want %q", lines, want)
		}
	}
	held("")

	status := box.AgentdStateFile(w.p, "status.json")
	if err := os.MkdirAll(filepath.Dir(status), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(`{"runs":[{"phase":"waiting","harness":"claude-code"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	held("A run on claude-code has not ended. Wait for it, or run sudo abox stop TASK, then sync again")
	if err := os.Remove(status); err != nil {
		t.Fatal(err)
	}

	w.onSystemctl = func(c sys.Cmd) sys.Result {
		if len(c.Args) > 0 && c.Args[0] == "list-units" && strings.Contains(strings.Join(c.Args, " "), "session-claude-code-") {
			return sys.Result{Stdout: []byte(box.DevUnitPrefix + "session-claude-code-1a2b.service loaded active running abox session\n")}
		}
		return sys.Result{}
	}
	held("A session of claude-code is open. Close it, then sync again")
}
