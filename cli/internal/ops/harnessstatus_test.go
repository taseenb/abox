package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/sys"
)

// harness.status says each installed harness, the default first; per harness the sessions open on it,
// the runs that ended today (the ledger; a run in flight is status.json's) and today's spend: its runs' and its
// sessions' (the audit's session.open lines; one with no harness is the default's). id keeps one; a word that is no
// id is refused, as is an id that is no harness's, and a harness not installed is named so.
func TestHarnessStatusSaysEachHarnesssActivity(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed(`"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))) +
		`,"claude-code":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))))
	two := `{"schema_version": 4, "harness": "opencode", "extensions": {"claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5"}},
  "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(w.d.P.ConfigDeployed, two)
	w.h.Runner.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "systemctl" && len(c.Args) > 5 && c.Args[0] == "list-units" && strings.Contains(c.Args[5], "-claude-code-")
	}).Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(box.DevUnitPrefix + "session-claude-code-1a2b.service loaded active running abox session\n" +
			box.DevUnitPrefix + "session-claude-code-3c4d.service loaded active running abox session\n")}
	})
	dir := box.AgentdStateDir(w.d.P)
	write(filepath.Join(dir, "status.json"), `{"runs":[{"run_id":"r9","harness":"claude-code","cost_usd":0.5}]}`)
	today, yesterday := "2026-11-10T", "2026-11-09T"
	write(filepath.Join(dir, "runs.jsonl"), strings.Join([]string{
		// Claude's: one ended today, one yesterday, one in flight (status.json's)
		`{"run_id":"r1","ts":"` + today + `08:00:00Z","stage":"run_started","harness":"claude-code"}`,
		`{"run_id":"r1","ts":"` + today + `08:10:00Z","stage":"run_finished","cost_total_usd":1.25}`,
		`{"run_id":"r2","ts":"` + yesterday + `08:00:00Z","stage":"run_started","harness":"claude-code"}`,
		`{"run_id":"r2","ts":"` + yesterday + `08:10:00Z","stage":"blocked","cost_total_usd":4}`,
		`{"run_id":"r9","ts":"` + today + `11:00:00Z","stage":"run_started","harness":"claude-code","cost_total_usd":0.5}`,
		// the default's: a line that names no harness; it began yesterday and ended today
		`{"run_id":"r3","ts":"` + yesterday + `23:50:00Z","stage":"run_started"}`,
		`{"run_id":"r3","ts":"` + today + `00:20:00Z","stage":"blocked","cost_total_usd":2}`,
	}, "\n")+"\n")
	write(filepath.Join(w.d.P.LogDir, AuditFile), strings.Join([]string{
		`{"ts":"` + today + `09:00:00Z","op":"session.open","args":{"harness":"claude-code","cost_usd":"0.75"},"outcome":"ok"}`,
		`{"ts":"` + today + `09:30:00Z","op":"session.open","args":{"cost_usd":"0.1"},"outcome":"ok"}`,
		`{"ts":"` + yesterday + `09:00:00Z","op":"session.open","args":{"harness":"claude-code","cost_usd":"9"},"outcome":"ok"}`,
	}, "\n")+"\n")

	a, line := w.ask("harness.status", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	st := a.Result.(*diag.HarnessStatus)
	if st.Default != "opencode" || len(st.Harnesses) != 2 || st.Harnesses[0].ID != "claude-code" || st.Harnesses[1].ID != "opencode" {
		t.Fatalf("the harnesses, by id: %s", line)
	}
	cc, oc := st.Harnesses[0], st.Harnesses[1]
	if oc.Sessions != 0 || cc.Sessions != 2 {
		t.Errorf("the sessions: %d %d", oc.Sessions, cc.Sessions)
	}
	if oc.Runs != (diag.HarnessRuns{EndedToday: 1, SpendToday: 2.1}) {
		t.Errorf("the default's runs: %+v", oc.Runs)
	}
	if cc.Runs != (diag.HarnessRuns{Running: 1, EndedToday: 1, SpendToday: 2.5}) {
		t.Errorf("Claude's runs: %+v", cc.Runs)
	}
	if cc.Checks != nil || strings.Contains(line, `"checks"`) {
		t.Errorf("no checks unless asked: %s", line)
	}

	if a, line := w.ask("harness.status", `{"id":"claude-code"}`); !a.OK || len(a.Result.(*diag.HarnessStatus).Harnesses) != 1 {
		t.Errorf("one harness: %s", line)
	}
	// checks: the doctor's rows about it that are not ok
	a, line = w.ask("harness.status", `{"id":"claude-code","checks":true}`)
	if !a.OK {
		t.Fatalf("checks: %s", line)
	}
	checks := a.Result.(*diag.HarnessStatus).Harnesses[0].Checks
	if len(checks) == 0 {
		t.Errorf("no row about Claude: %s", line)
	}
	for _, c := range checks {
		if c.Harness != "claude-code" || c.Status == diag.StatusOK {
			t.Errorf("a row kept: %+v", c)
		}
	}
	for args, detail := range map[string]string{
		`{"id":"Nope!"}`:  `"Nope!" is not a harness id`,
		`{"id":"docker"}`: `"docker" is not a harness id`,
	} {
		if a, line := w.ask("harness.status", args); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("%s: %s", args, line)
		}
	}
	if a, line := w.ask("harness.status", `{"what":1}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("an unknown key: %s", line)
	}
	w.installed(`"opencode":` + string(clitest.HarnessRecord(t, clitest.ReleaseHarness("opencode"))))
	want := "claude-code is not installed. Run sudo abox ext add claude-code"
	if a, line := w.ask("harness.status", `{"id":"claude-code"}`); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != want {
		t.Errorf("a harness not installed: %s", line)
	}
}
