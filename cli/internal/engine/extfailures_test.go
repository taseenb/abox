package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// reason: the one failed extension's own error (ExtensionsFailed adds the way out), else err's text.
func reason(err error) string {
	var f *apply.ExtensionsFailed
	if errors.As(err, &f) && len(f.Failures) == 1 {
		return "extension " + f.Failures[0].ID + ": " + f.Failures[0].Err.Error()
	}
	return err.Error()
}

const bothConfig = `{"extensions": {"ext-test": {}, "ext-dep": {}}}`

// failingDep: ext-dep stands alone (no requires) with a package whose install fails; ext-test's installs.
func failingDep(w *extWorld) ext.Desired {
	w.edit("ext-dep", func(m map[string]any) {
		delete(m, "requires")
		m["packages"] = map[string]any{"apt": []any{"ext-dep-pkg"}}
	})
	w.pkgs.failOn = "ext-dep-pkg"
	d := w.desired(bothConfig)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 2 || changes[0].ID != "ext-dep" {
		w.t.Fatalf("the plan's order: %+v %v", changes, err)
	}
	return d
}

// The first extension in the order fails: the second converges all the same, and the failure comes back collected,
// named with its way out.
func TestAFailedExtensionLeavesTheNextToConverge(t *testing.T) {
	w := newExtWorld(t)
	err := w.e.Apply(failingDep(w))
	var failed *apply.ExtensionsFailed
	if !errors.As(err, &failed) || !slices.Equal(failed.IDs(), []string{"ext-dep"}) {
		t.Fatalf("apply: %v", err)
	}
	if want := "Run sudo abox ext status ext-dep to see why, or sudo abox ext remove ext-dep to remove it."; !strings.Contains(err.Error(), want) {
		t.Errorf("no way out: %v", err)
	}
	if st := w.state(); st["ext-dep"].Status != ext.StatusFailed || st["ext-test"].Status != ext.StatusInstalled {
		t.Errorf("records: ext-dep %+v, ext-test %+v", st["ext-dep"].Status, st["ext-test"].Status)
	}
	// the steps after the loop ran: the summary names what converged
	if data, err := os.ReadFile(filepath.Join(w.p.Etc, SummaryFile)); err != nil || !strings.Contains(string(data), `"ext-test"`) || strings.Contains(string(data), `"ext-dep"`) {
		t.Errorf("summary (%v): %s", err, data)
	}
}

// An extension that requires a failed one is not converged in the same apply: it is named among the failures.
func TestAnExtensionRequiringAFailedOneWaits(t *testing.T) {
	w := newExtWorld(t)
	w.pkgs.failOn = "ext-test-pkg"
	err := w.e.Apply(w.desired(bothConfig))
	var failed *apply.ExtensionsFailed
	if !errors.As(err, &failed) || !slices.Equal(failed.IDs(), []string{"ext-test", "ext-dep"}) {
		t.Fatalf("apply: %v", err)
	}
	if got := failed.Failures[1].Err.Error(); got != "it requires ext-test, which failed" {
		t.Errorf("the dependent's reason: %q", got)
	}
	if _, ok := w.state()["ext-dep"]; ok {
		t.Error("the dependent was converged")
	}
}

// The active harness's failure stops the step at once: the core's units are ordered around it.
func TestTheHarnessFailureStopsTheStep(t *testing.T) {
	w := newExtWorld(t)
	d := failingDep(w)
	w.e.cfg = &box.Config{Harness: "ext-dep"}
	err := w.e.Apply(d)
	var failed *apply.ExtensionsFailed
	if err == nil || errors.As(err, &failed) || !strings.HasPrefix(err.Error(), "extension ext-dep: ") {
		t.Fatalf("apply: %v", err)
	}
	if _, ok := w.state()["ext-test"]; ok {
		t.Error("an extension after the harness was converged")
	}
}

// Under an upgrade the step stops at the first failure: the upgrade's rollback wants it.
func TestAnUpgradesStepStopsAtTheFirstFailure(t *testing.T) {
	w := newExtWorld(t)
	d := failingDep(w)
	snap := filepath.Join(w.root, "snapshot")
	if err := os.MkdirAll(snap, 0o755); err != nil {
		t.Fatal(err)
	}
	w.env[UpgradeSnapshotEnv] = snap
	err := w.e.Apply(d)
	var failed *apply.ExtensionsFailed
	if err == nil || errors.As(err, &failed) || !strings.HasPrefix(err.Error(), "extension ext-dep: ") {
		t.Fatalf("apply: %v", err)
	}
	if _, ok := w.state()["ext-test"]; ok {
		t.Error("an extension after the failure was converged")
	}
}
