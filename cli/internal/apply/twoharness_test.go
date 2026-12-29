package apply

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The box's harnesses are its default first, then every other installed harness, whichever the default; a box with one
// harness has that one.
func TestTheBoxsHarnessesAreTheDefaultFirst(t *testing.T) {
	for _, c := range []struct{ def, other string }{{"opencode", "claude-code"}, {"claude-code", "opencode"}} {
		w := newWorld(t, `{"schema_version":4}`)
		clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness(c.def), clitest.ReleaseHarness(c.other))
		if got := HarnessesAt(w.b.S.FS, w.b.P); strings.Join(got, " ") != c.def+" "+c.other {
			t.Errorf("default %s: HarnessesAt %v", c.def, got)
		}
		if got := w.b.Harnesses(); strings.Join(got, " ") != c.def+" "+c.other {
			t.Errorf("default %s: Box.Harnesses %v", c.def, got)
		}
		if got := HarnessAt(w.b.S.FS, w.b.P); got != c.def {
			t.Errorf("default %s: HarnessAt %q", c.def, got)
		}
	}
	w := newWorld(t, `{"schema_version":4}`)
	clitest.ActiveHarness(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseUnit("opencode"))
	if got := HarnessesAt(w.b.S.FS, w.b.P); strings.Join(got, " ") != "opencode" {
		t.Errorf("one harness: %v", got)
	}
}

// With two harnesses installed, neither's rendered folder goes, nor its records (TestAnotherHarnessesRenderedFolderGoes:
// a harness not installed, its folder goes).
func TestAnInstalledHarnesssFolderStays(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	var kept []string
	for _, id := range []string{"opencode", "claude-code"} {
		f := filepath.Join(HarnessConfigDir(w.b.P, id), "kept.json")
		writeFile(t, f, "{}\n")
		kept = append(kept, f)
	}
	if err := w.b.Record(func(in *box.Instance) error {
		for _, f := range kept {
			in.AddFile(f, "file", "")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.dropOtherHarnessFolders(); err != nil {
		t.Fatal(err)
	}
	in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	for _, f := range kept {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("an installed harness's folder went: %v", err)
		}
		if !slices.ContainsFunc(in.Files, func(r box.InstanceFileRecord) bool { return r.Path == f }) {
			t.Errorf("%s's record went", f)
		}
	}
}

// Each harness the configuration holds is rendered into its own folder and records its own restart paths; the plan has a
// section for each, the default's first; after the write, neither drifts and the check finds nothing. (The plan's
// sections are asked directly; ops' TestASecondHarnessIsAddedBesideTheDefault plans and applies a whole add.)
func TestEveryHarnessOfTheConfigurationIsRendered(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	clitest.TwoHarnesses(t, w.root, clitest.ReleaseHarness("opencode"), clitest.ReleaseHarness("claude-code"))
	def, others := w.b.harnessPlans(w.b.P.ConfigDeployed)
	if def.ID != "opencode" || def.State != HarnessNew || len(others) != 1 || others[0].ID != "claude-code" ||
		others[0].State != HarnessNew {
		t.Fatalf("the plan's sections: %+v %+v", def, others)
	}
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	for _, id := range []string{"opencode", "claude-code"} {
		if entries, err := os.ReadDir(HarnessConfigDir(w.b.P, id)); err != nil || len(entries) == 0 {
			t.Errorf("%s's folder: %v %v", id, entries, err)
		}
		if len(ext.HarnessRestartOf(in, id)) == 0 {
			t.Errorf("%s's restart paths are not recorded", id)
		}
	}
	if drift, err := w.b.HarnessDrift(); err != nil || len(drift) > 0 {
		t.Errorf("the drift after the write: %v %v", drift, err)
	}
	if problems, err := w.b.CheckRender(w.b.P.ConfigDeployed); err != nil || problems != nil {
		t.Errorf("the check: %v %v", problems, err)
	}
	def, others = w.b.harnessPlans(w.b.P.ConfigDeployed)
	if def.State != HarnessUnchanged || len(others) != 1 || others[0].State != HarnessUnchanged {
		t.Errorf("the plan after the write: %+v %+v", def, others)
	}
	// another harness's drift names it
	entries, _ := os.ReadDir(HarnessConfigDir(w.b.P, "claude-code"))
	i := slices.IndexFunc(entries, func(e os.DirEntry) bool { return e.Type().IsRegular() })
	if i < 0 {
		t.Fatal("claude-code's folder has no file")
	}
	changed := filepath.Join(HarnessConfigDir(w.b.P, "claude-code"), entries[i].Name())
	if err := os.Chmod(changed, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, changed, "changed\n")
	if drift, _ := w.b.HarnessDrift(); len(drift) != 1 || !strings.HasPrefix(drift[0], "claude-code: change ") {
		t.Errorf("another harness's drift: %v", drift)
	}
}
