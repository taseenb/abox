package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func releaseManifest(t *testing.T, id string) *ext.Manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "extensions", id, "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A harness's service starts on use: the converge starts its socket only, restarts a changed service only while it
// runs, and asks its /health only when it or its socket changed.
func TestAHarnessServiceStartsOnUse(t *testing.T) {
	w := newExtWorld(t)
	m := releaseManifest(t, "opencode")
	unit, socket := ext.HarnessUnit(m), ext.HarnessSocket(m.ID)
	if !m.OnUseUnit(unit) || !slices.Equal(m.OnUseSockets(unit), []string{socket}) {
		t.Fatalf("%s does not start on use from %s: %v", unit, socket, m.OnUseSockets(unit))
	}
	active := false
	w.onSystemctl = func(c sys.Cmd) sys.Result {
		if slices.Equal(c.Args, []string{"is-active", "--quiet", unit}) && !active {
			return sys.Result{ExitCode: 3}
		}
		return sys.Result{}
	}
	if err := w.e.startUnits(m, []string{unit}); err != nil {
		t.Fatal(err)
	}
	calls := w.run.Calls()
	for _, c := range []string{"systemctl enable " + socket, "systemctl start " + socket} {
		if !slices.Contains(calls, c) {
			t.Errorf("no %q: %q", c, calls)
		}
	}
	for _, c := range []string{"systemctl enable " + unit, "systemctl start " + unit, "systemctl restart " + unit} {
		if slices.Contains(calls, c) {
			t.Errorf("an idle harness's service was %q: %q", c, calls)
		}
	}
	active = true
	before := len(w.run.Calls())
	if err := w.e.startUnits(m, []string{unit}); err != nil {
		t.Fatal(err)
	}
	if after := w.run.Calls()[before:]; !slices.Contains(after, "systemctl restart "+unit) {
		t.Errorf("a changed running harness: %q", after)
	}
	before = len(w.run.Calls())
	if err := w.e.startUnits(m, nil); err != nil {
		t.Fatal(err)
	}
	if after := w.run.Calls()[before:]; slices.Contains(after, "systemctl restart "+unit) {
		t.Errorf("an unchanged harness restarted: %q", after)
	}
	if healthOwed(m, ext.HarnessContract, nil) || !healthOwed(m, ext.HarnessContract, []string{unit}) || !healthOwed(m, ext.HarnessContract, []string{socket}) {
		t.Error("the health wait asks an unchanged harness, or not a changed one")
	}
	if gh := releaseManifest(t, "github"); !healthOwed(gh, "trigger@1", nil) || gh.OnUseUnit(gh.ProviderUnit("trigger@1")) {
		t.Error("a provider started at boot is not asked its health, or starts on use")
	}
}
