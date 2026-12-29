package diag

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

func fixWorld(t *testing.T) *phase2World {
	t.Helper()
	w := newPhase2World(t)
	// the recorded box had no web socket: the repair installs it new, which restarts nothing
	_ = os.Remove(filepath.Join(w.p.Systemd, "abox-web.socket"))
	for _, tool := range []string{"rsync", "chown", "chmod"} {
		w.write("bin/"+tool, "#!/bin/sh\n", 0o755)
		w.run.On(tool).Exits(0)
	}
	w.env["PATH"] = filepath.Join(w.root, "bin")
	w.run.On("systemctl").Exits(0)
	w.d.opt.Fix = true
	return w
}

// repair: the repair's log and warnings in the world's output, no lines.
func (w *phase2World) repair() Repair { return Repair{Details: &w.out, Warn: &w.out} }

// repairLines records a repair's lines as a command shows them: "✓ words", "✗ words", "! words"; none for a step that
// ends with no words.
type repairLines struct{ said []string }

func (l *repairLines) Start(string) func(bool, string) {
	return func(ok bool, words string) {
		switch {
		case words == "":
		case ok:
			l.said = append(l.said, "✓ "+words)
		default:
			l.said = append(l.said, "✗ "+words)
		}
	}
}

func (l *repairLines) Warn(words string) { l.said = append(l.said, "! "+words) }

func (w *phase2World) converged() *phase2World {
	w.t.Helper()
	if err := w.d.Fix(w.repair()); err != nil {
		w.t.Fatal(err)
	}
	w.out.Reset()
	w.mark = len(w.run.Calls())
	return w
}

// fixCalls: the repair's calls; bare leaves out those that follow the world's own files and states.
func (w *phase2World) fixCalls(bare bool) []string {
	var calls []string
	for _, call := range w.run.Calls()[w.mark:] {
		if !stubLogged(call) {
			continue
		}
		if bare && regexp.MustCompile(`^systemctl (restart |reload |daemon-reload$|is-active |show )`).MatchString(call) {
			continue
		}
		calls = append(calls, w.normalized(call))
	}
	return calls
}

func (w *phase2World) restarts() []string {
	var units []string
	for _, call := range w.run.Calls()[w.mark:] {
		if unit, ok := strings.CutPrefix(call, "systemctl restart "); ok {
			units = append(units, unit)
		}
		if unit, ok := strings.CutPrefix(call, "systemctl reload "); ok {
			units = append(units, "reload "+unit)
		}
	}
	return units
}

func (w *phase2World) startedWith(units ...string) {
	for _, u := range units {
		w.d.quietBox().RecordCoreUnit(u)
	}
}

func recordedRepairCalls(t *testing.T, world string) []string {
	t.Helper()
	var calls []string
	for _, line := range strings.Split(clitest.Replayed(t, "diag", "fix/"+world, "calls"), "\n") {
		switch {
		case line == "nft list table inet abox":
			continue
		// the repair's calls are systemctl's, and the look at the firewall's table; the re-check starts at the first other one
		case !strings.HasPrefix(line, "systemctl "):
			return calls
		case regexp.MustCompile(`^systemctl (restart |reload |daemon-reload$|is-active |show )`).MatchString(line):
			continue
		}
		calls = append(calls, line)
	}
	return calls
}

func TestTheRepairMakesTheRecordedCalls(t *testing.T) {
	w := fixWorld(t)
	w.recordOnUse() // OpenCode starts on use and rests, as on the recorded box
	_ = os.Chmod(w.p.Bin, 0o700)
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(w.fixCalls(true), "\n"), strings.Join(recordedRepairCalls(t, "drift"), "\n"); got != want {
		t.Errorf("calls:\n%s\nrecorded:\n%s", got, want)
	}
	want := "   ownership manifest applied\n   the repair finished. Checking again\n"
	if got := w.out.String(); got != want {
		t.Errorf("output %q, want %q", got, want)
	}
	if info, err := os.Stat(w.p.Bin); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the manifest was not applied: %v %v", info.Mode(), err)
	}
}

// The repair takes the web account's access away from the service home; nothing is deleted.
func TestTheRepairTightensTheServiceHome(t *testing.T) {
	w := fixWorld(t)
	w.write("home/abox/.bashrc", "x\n", 0o644)
	w.write("home/abox/.local/state/abox/agentd.lock", "", 0o644)
	if err := os.Chmod(w.p.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if want := "   took the web account's access away from 2 path(s) of " + w.p.Home + " that agentd does not share\n"; !strings.Contains(w.out.String(), want) {
		t.Errorf("no %q in %q", want, w.out.String())
	}
	for _, f := range []string{".bashrc", ".local/state/abox/agentd.lock"} {
		if info, err := os.Stat(filepath.Join(w.p.Home, f)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, info, err)
		}
	}
}

// Each repair is a line: what it fixed (a unit restarted), what it could not (its warning on its own writer); a repair
// with nothing to fix leaves none. Its log is the details.
func TestTheRepairShowsALinePerRepair(t *testing.T) {
	for _, failed := range []bool{false, true} {
		w := fixWorld(t).converged()
		w.inactive[agentdUnit] = true
		units := "✓ Fixed: the units · agentd"
		if failed {
			w.run.OnFirst(func(c sys.Cmd) bool { return c.Name == "systemctl" && slices.Contains(c.Args, "enable") }).Exits(1)
			units = "✗ Could not fix: the units"
		}
		lines := &repairLines{}
		var details, warnings strings.Builder
		if err := w.d.Fix(Repair{Steps: lines, Details: &details, Warn: &warnings}); err != nil {
			t.Fatal(err)
		}
		if len(lines.said) != 3 || lines.said[0] != "✓ Fixed: ownership and modes" ||
			lines.said[1] != "✓ Fixed: the units and the harness's configuration" || !strings.HasPrefix(lines.said[2], units) {
			t.Errorf("failed %v: lines %q", failed, lines.said)
		}
		if failed != strings.HasPrefix(warnings.String(), "abox: warning: ") || strings.Contains(warnings.String(), "   ") {
			t.Errorf("failed %v: warnings %q", failed, warnings.String())
		}
		if details.String() != "   ownership manifest applied\n   the repair finished. Checking again\n" {
			t.Errorf("failed %v: details %q", failed, details.String())
		}
	}
}

func TestTheRepairRestartsNothingThatRuns(t *testing.T) {
	w := fixWorld(t).converged()
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if got := w.restarts(); len(got) > 0 {
		t.Errorf("restarted %q", got)
	}
}

func TestTheRepairRestartsWhatIsNotActive(t *testing.T) {
	for _, c := range []struct {
		inactive string
		want     string
	}{
		{serverUnit, serverUnit + " reload " + agentdUnit},
		{agentdUnit, agentdUnit},
		{webUnit, webUnit},
	} {
		t.Run(c.inactive, func(t *testing.T) {
			w := fixWorld(t).converged()
			w.inactive[c.inactive] = true
			if err := w.d.Fix(w.repair()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(w.restarts(), " "); got != c.want {
				t.Errorf("restarted %q, want %q", got, c.want)
			}
		})
	}
}

// A stale provider-env is rendered again: the server restarts and agentd reloads.
func TestTheRepairRestartsWhatItChanged(t *testing.T) {
	w := fixWorld(t).converged()
	_ = os.Remove(filepath.Join(w.p.Etc, "provider-env")) // root's 0444 once rendered
	w.write("etc/abox/provider-env", "STALE=1\n", 0o644)
	w.startedWith(serverUnit, agentdUnit)
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(w.restarts(), " "), serverUnit+" reload "+agentdUnit; got != want {
		t.Errorf("restarted %q, want %q", got, want)
	}
}

func TestTheRepairRestartsTheUnitItRendered(t *testing.T) {
	for _, c := range []struct{ unit, file string }{
		{agentdUnit, "abox-agentd.service"},
		{webUnit, "abox-web.service"},
	} {
		t.Run(c.unit, func(t *testing.T) {
			w := fixWorld(t).converged()
			path := filepath.Join(w.p.Systemd, c.file)
			if err := os.WriteFile(path, []byte("[Unit]\nDescription=stale\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			w.startedWith(c.unit)
			if err := w.d.Fix(w.repair()); err != nil {
				t.Fatal(err)
			}
			if got, want := strings.Join(w.restarts(), " "), c.unit; got != want {
				t.Errorf("restarted %q, want %q", got, want)
			}
		})
	}
}

// The hung windows are check_agentd's `>`: exactly 900 s (a run) or 1800 s (idle) is not hung.
func TestTheRepairsHungWindowsAreStrict(t *testing.T) {
	for _, c := range []struct {
		state   string
		seconds int
		restart bool
	}{
		{"running", 900, false}, {"running", 901, true},
		{"idle", 1800, false}, {"idle", 1801, true},
	} {
		w := fixWorld(t).converged()
		stamp := w.sess.Now().Add(-time.Duration(c.seconds) * time.Second).UTC().Format("2006-01-02T15:04:05Z")
		w.status(`{"state":"` + c.state + `","heartbeat":"` + stamp + `"}`)
		if err := w.d.Fix(w.repair()); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(strings.Join(w.restarts(), " "), agentdUnit); got != c.restart {
			t.Errorf("%s %d s: daemon restarted %v, want %v (%v)", c.state, c.seconds, got, c.restart, w.restarts())
		}
	}
}

func TestTheRepairRestartsAHungDaemon(t *testing.T) {
	for _, c := range []struct {
		name    string
		state   string
		minutes int
		paused  bool
		restart bool
	}{
		{"working-stale", "running", 16, false, true},
		{"working-fresh", "running", 14, false, false},
		{"idle-stale", "idle", 31, false, true},
		{"idle-fresh", "idle", 29, false, false},
		{"paused", "running", 60, true, false},
		{"error", "error", 60, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := fixWorld(t).converged()
			w.status(`{"state":"` + c.state + `","heartbeat":"` + w.ago(c.minutes) + `"}`)
			if c.paused {
				w.write("etc/abox/STANDBY", "", 0o644)
			}
			if err := w.d.Fix(w.repair()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(strings.Join(w.restarts(), " "), agentdUnit); got != c.restart {
				t.Errorf("daemon restarted: %v, want %v (%v)", got, c.restart, w.restarts())
			}
		})
	}
}

func TestTheRepairLeavesADisabledWebUIOff(t *testing.T) {
	w := fixWorld(t)
	w.recordOnUse()
	w.writeManifest(w.onUse(boxInstalled), `,"web":{"enabled":false}`)
	w.inactive[webUnit] = true
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	for _, call := range w.run.Calls()[w.mark:] {
		if strings.HasSuffix(call, " "+webUnit) && !strings.HasPrefix(call, "systemctl is-") {
			t.Errorf("the web unit was touched: %s", call)
		}
	}
	if got, want := strings.Join(w.fixCalls(true), "\n"), strings.Join(recordedRepairCalls(t, "web-disabled"), "\n"); got != want {
		t.Errorf("calls:\n%s\nrecorded:\n%s", got, want)
	}
}

func TestTheRepairSaysALostMarker(t *testing.T) {
	w := fixWorld(t)
	w.passwd = "abox:x:1001:1001::" + w.p.Home + ":/usr/sbin/nologin"
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if want := "abox: warning: account abox lost its marker. abox does not repair an ownership marker automatically\n"; !strings.Contains(w.out.String(), want) {
		t.Errorf("missing %q in %q", want, w.out.String())
	}
}

func TestTheChecksAfterTheRepairReadTheBoxAgain(t *testing.T) {
	w := fixWorld(t)
	_ = os.Chmod(w.p.Bin, 0o700)
	_ = w.d.manifestInfo() // read before the repair: the checks must not see this copy
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if w.d.manifestRead || w.d.deployedRead || w.d.statusRead {
		t.Error("the repair kept what it read before")
	}
	_ = os.Chmod(w.p.Bin, 0o700)
	report := w.checkup((*Doctor).checkManifest)
	wantChecks(t, report.Checks, ok("manifest", "drift repaired"))
	if len(report.Notes) != 0 {
		t.Errorf("a repaired drift printed its lines: %v", report.Notes)
	}
	w.writeManifest(memoryInstalled, `,"units":["abox-gone.service"]`)
	w.d.forget()
	wantChecks(t, w.checkup((*Doctor).checkInstanceDrift).Checks[1:],
		warn("manifest drift", "1 missing object(s). Run the installer again to restore them"))
}

// A drift the repair cannot remove (a link) is a failure, not "drift repaired".
func TestTheManifestCheckUnderFixSaysADriftThatRemains(t *testing.T) {
	w := fixWorld(t)
	linkRow(t, w.p.LogDir)
	report := w.checkup((*Doctor).checkManifest)
	wantChecks(t, report.Checks, fail("manifest", "drift remains after the repair"))
	if want := "      [fail] " + w.p.LogDir + " mode " + linkMode(t, w.p.LogDir) + ", expected 0750\n"; len(report.Notes) != 1 || report.Notes[0].Text != want {
		t.Errorf("drift lines: %+v, want %q", report.Notes, want)
	}
}

func TestTheChecksPrintAsTheyRun(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Chmod(w.p.Bin, 0o700)
	var live strings.Builder
	w.d.opt.Live = &live
	report := w.d.Run()
	if len(report.Notes) == 0 {
		t.Fatal("the world printed no note between the checks")
	}
	var whole, summary strings.Builder
	report.Human(&whole)
	report.Summary(&summary)
	if live.String()+summary.String() != whole.String() {
		t.Errorf("printed as it ran:\n%s\nthe report:\n%s", live.String(), whole.String())
	}
}

// The repair leaves an installed extension's units to the extensions' engine.
func TestTheRepairLeavesTheExtensionsUnitsToTheirEngine(t *testing.T) {
	w := fixWorld(t)
	unit := filepath.Join(w.p.Systemd, "abox-hindsight.service")
	w.write(w.rel(unit), "[Unit]\nDescription=hindsight: hindsight\n", 0o644)
	w.inactive["abox-hindsight.service"] = true
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	for _, call := range w.run.Calls() {
		if strings.Contains(call, "abox-hindsight") {
			t.Errorf("a call for Memory's unit: %q", call)
		}
	}
	if data, err := os.ReadFile(unit); err != nil || string(data) != "[Unit]\nDescription=hindsight: hindsight\n" {
		t.Errorf("Memory's unit was rewritten: %q %v", data, err)
	}
}

// A repair keeps restarting a stopped server at once, runs or not; the restart owed for later is then done.
func TestARepairsServerRestartEndsTheOwedOne(t *testing.T) {
	for _, down := range []bool{false, true} {
		w := fixWorld(t).converged()
		w.status(`{"state":"running","runs":[{"source":"github","thread":"o/r#8","repo":"o/r","phase":"building"}]}`)
		w.write("etc/abox/restart-owed", `{"units":[{"unit":"abox-opencode.service","reason":"r","at":"2026-11-13T11:00:00Z"}]}`+"\n", 0o644)
		w.inactive[serverUnit] = down
		if err := w.d.Fix(w.repair()); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(filepath.Join(w.p.Etc, "restart-owed"))
		if restarted := strings.Contains(strings.Join(w.restarts(), " "), serverUnit); restarted != down || (err == nil) == down {
			t.Errorf("server down %v: restarts %v, owed file %v", down, w.restarts(), err)
		}
	}
}

// With claude-code the harness, the repair puts back ~/.claude/skills, root's link to the store.
func TestTheRepairPutsClaudesSkillsLinkBack(t *testing.T) {
	w := fixWorld(t)
	w.write("etc/abox/config.json", `{"schema_version":1,"extensions":{"claude-code":{}}}`, 0o644)
	if err := os.MkdirAll(w.agentsHome(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.d.Fix(w.repair()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(w.agentsHome(), ".claude", "skills")); err != nil || got != filepath.Join(w.agentsHome(), ".agents", "skills") {
		t.Fatalf("~/.claude/skills = %q, %v (%s)", got, err, w.out.String())
	}
}

const serverUnit = "abox-opencode.service"
