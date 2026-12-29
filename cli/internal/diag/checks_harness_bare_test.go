package diag

import (
	"os"
	"path/filepath"
	"testing"
)

// noHarnessRow: the doctor's harness row on a box with no harness installed and none configured, the release's
// harnesses named from the catalog.
const noHarnessRow = "This box has no harness, so no work starts. Run sudo abox ext add claude-code or sudo abox ext add opencode to add one"

const bareConfig = `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {"max_fix_loops": 2}, "extensions": {}}`

// A healthy box not extended yet passes its doctor: no extension installed and none configured, the whole
// run exits 0, its harness row a warning that names the catalog's harnesses.
func TestABoxNotExtendedYetPassesItsDoctor(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Remove(filepath.Join(w.p.Systemd, "abox-opencode.service"))
	for _, rel := range []string{"etc/abox/config.json", "home/tester/.abox/config.json"} {
		w.write(rel, bareConfig, 0o644)
	}
	w.writeManifest()
	gatewayBox(t, w.doctorWorld, "s3cr3t-value", "s3cr3t-value", 0)
	w.newDoctor()
	got := w.d.Run()
	var harness *Check
	for i, c := range got.Checks {
		if c.Name == "harness" {
			harness = &got.Checks[i]
		}
	}
	if harness == nil || harness.Status != StatusWarn || harness.Detail != noHarnessRow {
		t.Errorf("the harness row: %+v\n%s", harness, showChecks(got.Checks))
	}
	if got.Failed() {
		t.Errorf("a box not extended yet fails its doctor:\n%s", showChecks(got.Checks))
	}
	// no harness, no place for a model: no row says to set one, which model set would refuse
	for _, c := range got.Checks {
		if c.Name == "model" {
			t.Errorf("a model row on a box with no harness: %+v", c)
		}
	}
}
