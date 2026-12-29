package diag

import (
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// With two harnesses installed, the doctor checks that each one's unit denies the other's own files and runs in its own
// group: a unit that does is ok, one that does not fails naming what it can read; with one harness, it says
// nothing.
func TestTheDoctorChecksEachHarnessIsDeniedTheOthersFiles(t *testing.T) {
	w := newDoctorWorld(t)
	if got := harnessRows(w.checkup((*Doctor).checkHarnessIsolation).Checks); len(got) != 0 {
		t.Fatalf("one harness: %s", showChecks(got))
	}
	open, closed := clitest.ReleaseHarness("claude-code"), clitest.ReleaseHarness("opencode")
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, closed)) + `,"claude-code":` +
		string(clitest.HarnessRecord(t, open)) + `}`)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"harness": "opencode", "extensions": {"claude-code": {},`, 1), 0o644)
	wall := "TemporaryFileSystem=" + w.p.Root + "/run/credentials:ro\n"
	unit := "[Service]\nGroup=abox-harness-opencode\n" + wall
	for _, p := range apply.HiddenFrom(w.sess.FS, w.p, "opencode", w.agentsHome()) {
		unit += "InaccessiblePaths=-" + p + "\n"
	}
	w.write("etc/systemd/system/"+clitest.ReleaseUnit("opencode"), unit, 0o644)
	w.write("etc/systemd/system/"+clitest.ReleaseUnit("claude-code"), "[Service]\n", 0o644)
	w.newDoctor()
	got := harnessRows(w.checkup((*Doctor).checkHarnessIsolation).Checks)
	if len(got) != 2 || got[0].Name != "opencode isolation" || got[0].Status != StatusOK ||
		got[1].Name != "claude-code isolation" || got[1].Status != StatusFail || !strings.Contains(got[1].Detail, w.agentsHome()+"/.config/opencode") ||
		!strings.Contains(got[1].Detail, "own group abox-harness-claude-code") || strings.Contains(got[0].Detail, "group") {
		t.Errorf("two harnesses: %s", showChecks(got))
	}

	// One path left open fails, and only the unit's own line counts (not a comment, not a deeper path)
	hidden := apply.HiddenFrom(w.sess.FS, w.p, "claude-code", w.agentsHome())
	if len(hidden) < 2 {
		t.Fatalf("claude-code is denied %v", hidden)
	}
	last := hidden[len(hidden)-1]
	for _, open := range []string{"#InaccessiblePaths=-" + last + "\n", "InaccessiblePaths=-" + last + "/deeper\n"} {
		unit = "[Service]\n" + wall
		for _, p := range hidden[:len(hidden)-1] {
			unit += "InaccessiblePaths=-" + p + "\n"
		}
		w.write("etc/systemd/system/"+clitest.ReleaseUnit("claude-code"), unit+open, 0o644)
		w.newDoctor()
		got = harnessRows(w.checkup((*Doctor).checkHarnessIsolation).Checks)
		if len(got) != 2 || got[1].Name != "claude-code isolation" || got[1].Status != StatusFail ||
			!strings.Contains(got[1].Detail, "can read "+last+", another") {
			t.Errorf("%q: %s", open, showChecks(got))
		}
	}

	// every path denied but no credentials' wall fails too, naming /run/credentials
	unit = "[Service]\n"
	for _, p := range hidden {
		unit += "InaccessiblePaths=-" + p + "\n"
	}
	w.write("etc/systemd/system/"+clitest.ReleaseUnit("claude-code"), unit, 0o644)
	w.newDoctor()
	got = harnessRows(w.checkup((*Doctor).checkHarnessIsolation).Checks)
	if len(got) != 2 || got[1].Status != StatusFail || !strings.Contains(got[1].Detail, "can read "+w.p.Root+"/run/credentials, another") {
		t.Errorf("no credentials' wall: %s", showChecks(got))
	}
}

// A harness besides the default gets its own rows (its unit, its rendered folder), and its unit is among the units'
// and the fix's; with one harness, nothing more.
func TestTheDoctorChecksTheOtherHarness(t *testing.T) {
	w := newDoctorWorld(t)
	if got := w.checkup((*Doctor).checkOtherHarnesses).Checks; len(got) != 0 {
		t.Fatalf("one harness: %s", showChecks(got))
	}
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) +
		`,"claude-code":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))) + `}`)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"harness": "opencode", "extensions": {"claude-code": {},`, 1), 0o644)
	w.write("etc/systemd/system/"+clitest.ReleaseUnit("opencode"), "[Service]\n", 0o644)
	w.write("etc/systemd/system/"+clitest.ReleaseUnit("claude-code"), "[Service]\n", 0o644)
	w.newDoctor()
	got := w.checkup((*Doctor).checkOtherHarnesses).Checks
	if len(got) == 0 || got[0].Name != "claude-code harness" || got[0].Status != StatusOK || !strings.Contains(got[0].Detail, clitest.ReleaseUnit("claude-code")) {
		t.Errorf("the other harness: %s", showChecks(got))
	}
	if units := w.d.harnessUnits(); strings.Join(units, " ") != clitest.ReleaseUnit("opencode")+" "+clitest.ReleaseUnit("claude-code") {
		t.Errorf("the harnesses' units: %v", units)
	}
}

// With two harnesses, the workspace helper, which belongs to no harness, holds the whole wall
// (apply.HarnessWall): every line there is ok, one line missing fails naming the path.
func TestTheDoctorChecksTheHelpersWall(t *testing.T) {
	w := newDoctorWorld(t)
	open, closed := clitest.ReleaseHarness("claude-code"), clitest.ReleaseHarness("opencode")
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, closed)) + `,"claude-code":` +
		string(clitest.HarnessRecord(t, open)) + `}`)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"harness": "opencode", "extensions": {"claude-code": {},`, 1), 0o644)
	wall := apply.HarnessWall(w.sess.FS, w.p, w.agentsHome())
	if len(wall) < 3 || !strings.HasPrefix(wall[len(wall)-1], "TemporaryFileSystem=") {
		t.Fatalf("the wall: %v", wall)
	}
	helper := func(lines []string) *Check {
		t.Helper()
		w.write("etc/systemd/system/"+box.WorkspaceServiceUnit, "[Service]\n"+strings.Join(lines, "\n")+"\n", 0o644)
		w.newDoctor()
		for _, c := range w.checkup((*Doctor).checkHarnessIsolation).Checks {
			if c.Name == "workspace helper isolation" {
				return &c
			}
		}
		t.Fatal("no workspace helper row")
		return nil
	}
	if c := helper(wall); c.Status != StatusOK {
		t.Errorf("the whole wall: %s", showChecks([]Check{*c}))
	}
	if c := helper(wall[1:]); c.Status != StatusFail || !strings.Contains(c.Detail, "can read "+strings.TrimPrefix(wall[0], "InaccessiblePaths=-")+", a harness's") {
		t.Errorf("one path open: %s", showChecks([]Check{*c}))
	}
	if c := helper(wall[:len(wall)-1]); c.Status != StatusFail || !strings.Contains(c.Detail, w.p.Root+"/run/credentials") {
		t.Errorf("no credentials' wall: %s", showChecks([]Check{*c}))
	}
}

// With two harnesses, the agents' user manager's drop-in holds the whole wall: ok when it does, a fail
// naming the path when a line is missing, and a fail saying the upgrade writes it when it is missing. A
// fail when the running manager lacks it, as systemd says; a warning when systemd's answer cannot say.
func TestTheDoctorChecksTheUserManagersWall(t *testing.T) {
	w := newDoctorWorld(t)
	w.env[box.AgentUIDEnv] = "1002"
	w.writeManifest(`,"extensions":{"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) + `,"claude-code":` +
		string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))) + `}`)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"harness": "opencode", "extensions": {"claude-code": {},`, 1), 0o644)
	// systemd's answer: the running manager started after its drop-in, until a case says otherwise
	since, code := "Fri 2100-01-01 00:00:00 UTC", 0
	listed := apply.UserWallDropIn(w.p, "1002")
	w.run.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "systemctl" &&
			strings.Join(c.Args, " ") == "show --timestamp=utc -p ActiveState -p ActiveEnterTimestamp -p DropInPaths -p NeedDaemonReload user@1002.service"
	}).Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("ActiveState=active\nActiveEnterTimestamp=" + since + "\nDropInPaths=" + listed + "\nNeedDaemonReload=no\n"), ExitCode: code}
	})
	// the row, said once: a fail never also says OK
	row := func() *Check {
		t.Helper()
		w.newDoctor()
		var rows []Check
		for _, c := range w.checkup((*Doctor).checkHarnessIsolation).Checks {
			if c.Name == "user manager isolation" {
				rows = append(rows, c)
			}
		}
		if len(rows) != 1 {
			t.Fatalf("%d user manager rows: %s", len(rows), showChecks(rows))
		}
		return &rows[0]
	}
	if c := row(); c.Status != StatusFail || !strings.Contains(c.Detail, "user@1002.service has no abox-wall.conf drop-in") ||
		!strings.HasSuffix(c.Detail, "Run sudo abox upgrade to write it again") {
		t.Errorf("no drop-in: %s", showChecks([]Check{*c}))
	}
	dropIn := strings.TrimPrefix(apply.UserWallDropIn(w.p, "1002"), w.p.Root+"/")
	w.write(dropIn, string(apply.UserWall(w.sess.FS, w.p, w.agentsHome(), "1002")), 0o644)
	if c := row(); c.Status != StatusOK || c.Detail != "user@1002.service cannot read any harness's own files or queue a cron or at job" {
		t.Errorf("the whole wall: %s", showChecks([]Check{*c}))
	}
	wall := apply.HarnessWall(w.sess.FS, w.p, w.agentsHome())
	// a drop-in with every path but not cron's and at's spool fails, and says the upgrade writes it
	w.write(dropIn, "[Service]\n"+strings.Join(wall, "\n")+"\n", 0o644)
	if c := row(); c.Status != StatusFail || !strings.Contains(c.Detail, "user@1002.service can queue a cron or at job") ||
		!strings.HasSuffix(c.Detail, "Run sudo abox upgrade to write it again") {
		t.Errorf("no spool line: %s", showChecks([]Check{*c}))
	}
	w.write(dropIn, "[Service]\n"+strings.Join(wall[1:], "\n")+"\n", 0o644)
	if c := row(); c.Status != StatusFail || !strings.Contains(c.Detail, "user@1002.service can read "+strings.TrimPrefix(wall[0], "InaccessiblePaths=-")+", a harness's") {
		t.Errorf("one path open: %s", showChecks([]Check{*c}))
	}
	// a line of the wall only inside another line (a comment) does not hide its path
	w.write(dropIn, "[Service]\n# "+wall[0]+"\n"+strings.Join(wall[1:], "\n")+"\n"+apply.UserSpoolWall(w.p.Root)+"\n", 0o644)
	if c := row(); c.Status != StatusFail || !strings.Contains(c.Detail, "user@1002.service can read "+strings.TrimPrefix(wall[0], "InaccessiblePaths=-")+", a harness's") {
		t.Errorf("a commented-out path: %s", showChecks([]Check{*c}))
	}

	// the whole wall written, but the running manager lacks it, as systemd says (apply.AskUserManager)
	w.write(dropIn, string(apply.UserWall(w.sess.FS, w.p, w.agentsHome(), "1002")), 0o644)
	since = "Mon 2000-01-03 00:00:00 UTC"
	if c := row(); c.Status != StatusFail ||
		!strings.Contains(c.Detail, "user@1002.service runs without its drop-in's wall (it started before its drop-in was written), so what it starts") ||
		!strings.HasSuffix(c.Detail, "Run sudo abox upgrade to restart it") {
		t.Errorf("started before its drop-in: %s", showChecks([]Check{*c}))
	}
	listed = ""
	if c := row(); c.Status != StatusFail || !strings.Contains(c.Detail, "(systemd has not read its drop-in)") {
		t.Errorf("not read: %s", showChecks([]Check{*c}))
	}
	since, listed = "Fri 2100-01-01 00:00:00 UTC", apply.UserWallDropIn(w.p, "1002")
	if c := row(); c.Status != StatusOK {
		t.Errorf("started after its drop-in: %s", showChecks([]Check{*c}))
	}
	// an answer that cannot say is not "walled": it warns, with the restart
	// as its fix
	for _, c := range []struct {
		name, since, why string
		code             int
	}{
		{"no start time", "n/a", "systemd gave no start time", 0},
		{"a query that fails", "Fri 2100-01-01 00:00:00 UTC", "systemd could not be asked", 1},
	} {
		since, code = c.since, c.code
		if got := row(); got.Status != StatusWarn ||
			got.Detail != "could not tell whether user@1002.service runs with its drop-in's wall ("+c.why+"). Run sudo systemctl restart user@1002.service to be sure it does" {
			t.Errorf("%s: %s", c.name, showChecks([]Check{*got}))
		}
	}
}

// harnessRows: the harnesses' own rows, the user manager's left out (its own test's).
func harnessRows(checks []Check) []Check {
	return slices.DeleteFunc(checks, func(c Check) bool { return c.Name == "user manager isolation" })
}
