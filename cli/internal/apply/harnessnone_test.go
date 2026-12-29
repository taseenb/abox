package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// No harness is a state: a configuration that names none renders, smokes and writes no harness, records
// no harness restart, and the core's units name no harness unit; it is not read as the default harness's.
func TestABoxThatNamesNoHarnessHasNone(t *testing.T) {
	const bare = `{"schema_version":4,"admin_user":"t","repos":[],"mentions":{"prefix":"/abox"},` +
		`"limits":{"max_fix_loops":2,"max_cost_per_run_usd":2,"max_cost_per_day_usd":15},"extensions":{}}`
	w := newWorld(t, bare)
	files, p := w.b.S.FS, w.b.P
	if id, unit, m := HarnessAt(files, p), HarnessUnitAt(files, p), ActiveHarnessManifest(files, p); id != "" || unit != "" || m != nil {
		t.Errorf("the harness %q, its unit %q, its manifest %v: want none", id, unit, m)
	}
	if pw, port := HarnessPassword(files, p), HarnessServesPort(files, p); pw != "" || port {
		t.Errorf("the server password %q, serves the port %v: want none", pw, port)
	}
	if units := w.b.Units.coreUnits(); len(units) != 2 || units[0].Unit != "abox-agentd.service" {
		t.Errorf("the core's units %+v: want agentd and the web only", units)
	}
	// no render (an id and files would be the default harness's render), no plan
	h, err := w.b.harnessRender(p.ConfigDeployed, nil)
	if err != nil || h.ID != "" || h.Unit != "" || len(h.R.Files) != 0 {
		t.Fatalf("the render: err %v, id %q, unit %q, %d files: want none", err, h.ID, h.Unit, len(h.R.Files))
	}
	if plan, others := w.b.harnessPlans(p.ConfigDeployed); others != nil || plan.ID != "" || plan.Dir != "" || len(plan.Lines) != 0 {
		t.Errorf("the plan: id %q, dir %q, %d lines: want none", plan.ID, plan.Dir, len(plan.Lines))
	}
	// the converge writes provider-env and nothing of a harness: no folder, no restart entry
	if err := w.b.Harness.ConvergeHarnessFiles(p.ConfigDeployed); err != nil {
		t.Fatalf("the converge: %v (%s)", err, w.err.String())
	}
	for _, id := range box.HarnessIDs() {
		if _, err := os.Stat(HarnessConfigDir(p, id)); err == nil {
			t.Errorf("%s was written for a box with no harness", HarnessConfigDir(p, id))
		}
	}
	in, err := box.LoadInstance(files, p.Instance)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range append(box.HarnessIDs(), "") {
		if got := ext.HarnessRestartOf(in, id); got != nil {
			t.Errorf("a restart entry for %q: %v", id, got)
		}
	}
	// the core's units: no After=/Wants= of a harness unit, ABOX_HARNESS and ABOX_HARNESS_UNIT name none
	for _, name := range []string{"abox-agentd.service", "abox-web.service"} {
		got, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(got), "\n") {
			k, v, _ := strings.Cut(line, "=")
			switch {
			case (k == "After" || k == "Wants" || k == "Requires") && strings.Contains(v, box.DefaultHarness()):
				t.Errorf("%s: %s names a harness unit", name, line)
			case line == "Environment=ABOX_HARNESS="+box.DefaultHarness() || strings.HasPrefix(line, "Environment=ABOX_HARNESS_UNIT=abox-"):
				t.Errorf("%s: %s names a harness", name, line)
			}
		}
		if !strings.Contains(string(got), "Environment=ABOX_HARNESS=\n") || !strings.Contains(string(got), "Environment=ABOX_HARNESS_UNIT=\n") {
			t.Errorf("%s: ABOX_HARNESS and ABOX_HARNESS_UNIT are not empty:\n%s", name, got)
		}
	}
}

// The reviewer's probe: a configuration that holds only github names no harness, and nothing reads it as the
// default harness's: no harness, no unit, no port, no restart inputs.
func TestAConfigurationWithOnlyGitHubHasNoHarness(t *testing.T) {
	const onlyGitHub = `{"schema_version":4,"admin_user":"t","repos":[],"extensions":{"github":{}}}`
	w := newWorld(t, onlyGitHub)
	files, p := w.b.S.FS, w.b.P
	if h := ReadConfig(files, p.ConfigDeployed).Harness; h != "" {
		t.Errorf("the configuration's harness %q: want none", h)
	}
	if id, unit, port, inputs := HarnessAt(files, p), HarnessUnitAt(files, p), HarnessServesPort(files, p), HarnessInputsAt(files, p); id != "" || unit != "" || port || inputs != nil {
		t.Errorf("HarnessAt %q, HarnessUnitAt %q, HarnessServesPort %v, HarnessInputsAt %v: want none", id, unit, port, inputs)
	}
}
