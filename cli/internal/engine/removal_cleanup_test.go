package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// A removal prunes empty /etc/abox/ext/ID/ and /opt/abox/tools/ID/ (never following a link) and resets every unit it
// removes.
func TestARemovalLeavesNoEmptyFolder(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	etcDir, toolsDir := filepath.Join(w.p.Etc, "ext/ext-test"), filepath.Join(w.p.Tree, "tools/ext-test")
	outside := filepath.Join(w.root, "elsewhere")
	if err := os.MkdirAll(filepath.Join(toolsDir, "1.0.0/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(toolsDir, "link")); err != nil {
		t.Fatal(err)
	}

	w.mustApply(ext.Desired{})
	if there(t, etcDir) {
		t.Errorf("the files' folder %s stays empty", etcDir)
	}
	if !there(t, toolsDir) || !there(t, filepath.Join(toolsDir, "link")) || !there(t, outside) || there(t, filepath.Join(toolsDir, "1.0.0")) {
		t.Errorf("the tools' folder: kept for the link (%v), its target kept (%v), the empty version folder gone (%v)",
			there(t, toolsDir), there(t, outside), !there(t, filepath.Join(toolsDir, "1.0.0")))
	}
	if calls := w.run.Calls(); !slices.Contains(calls, "systemctl reset-failed abox-ext-test.service") {
		t.Errorf("abox's own extension's units were not reset: %q", calls)
	}

	if err := os.Remove(filepath.Join(toolsDir, "link")); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(extTestConfig))
	w.mustApply(ext.Desired{})
	if there(t, toolsDir) || there(t, etcDir) {
		t.Errorf("after the second removal: tools %v, etc %v", there(t, toolsDir), there(t, etcDir))
	}
}

// A removal resets each removed unit: under PrivatePIDs= a SIGTERM-ignoring service would stay in `systemctl --failed`.
func TestAnOutsideRemovalLeavesNoFailedUnit(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	w.mustApply(ext.Desired{})
	calls := w.run.Calls()
	for _, u := range []string{"abox-hello.service", "abox-hello-tick.service"} {
		reset := slices.Index(calls, "systemctl reset-failed "+u)
		if reset < 0 || reset < slices.Index(calls, "systemctl disable --now "+u) {
			t.Errorf("%s: no reset-failed after its removal: %q", u, calls)
		}
	}
}
