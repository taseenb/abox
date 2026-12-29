package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An extension's agents service is used by the runs. Its first start is not deferred; a change with runs in flight is
// owed (listed, new runs wait) and abox restart-owed restarts it when idle. A removal stops it at once, dropping the debt.
func TestAnAgentsServiceRestartsWhenNoRunIsInFlight(t *testing.T) {
	const unit = "ext-test-agent.service"
	w := newExtWorld(t)
	status := func(text string) {
		t.Helper()
		dir := box.AgentdStateDir(w.p)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const twoRuns = `{"state":"running","runs":[{"run_id":"a","phase":"building"},{"run_id":"b","phase":"triaging"}]}`
	running := false
	w.onAgents = func(c sys.Cmd) sys.Result {
		if strings.HasSuffix(strings.Join(c.Args, " "), "systemctl --user is-active --quiet "+unit) && !running {
			return sys.Result{ExitCode: 3}
		}
		return sys.Result{}
	}
	restarts := func(from int) int {
		n := 0
		for _, c := range w.run.Calls()[from:] {
			if strings.HasSuffix(c, "systemctl --user restart "+unit) {
				n++
			}
		}
		return n
	}
	owed := func() []string {
		o, _ := apply.ReadRestartOwed(sys.OSFS{}, w.p)
		return o.Names()
	}

	status(twoRuns)
	w.mustApply(w.desired(extTestConfig))
	if restarts(0) != 1 || owed() != nil {
		t.Fatalf("the first start: %d restarts, owed %q\n%s", restarts(0), owed(), w.text())
	}

	running = true
	change := func(greeting string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(w.home, ".config/systemd/user", unit), []byte("[Unit]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.out.Reset()
		w.mustApply(w.desired(strings.Replace(extTestConfig, `"hi"`, `"`+greeting+`"`, 1)))
	}
	mark := len(w.run.Calls())
	change("ho")
	if restarts(mark) != 0 || strings.Join(owed(), ",") != "ext-test-agent (agents)" {
		t.Fatalf("under the runs: %d restarts, owed %q\n%s", restarts(mark), owed(), w.text())
	}
	if !strings.Contains(w.out.String(), "ext-test-agent (agents): restart when 2 runs finish (extension ext-test: its unit changed); new runs wait\n") {
		t.Errorf("not said:\n%s", w.out.String())
	}
	o, _ := apply.ReadRestartOwed(sys.OSFS{}, w.p)
	if u := o.Units[0]; u.Unit != unit || u.As != ext.AsAgents || u.Reason != "extension ext-test: its unit changed" || u.At == "" {
		t.Errorf("the owed entry %+v", u)
	}

	mark = len(w.run.Calls())
	if w.e.B.RestartOwedUnits() || restarts(mark) != 0 || owed() == nil {
		t.Fatalf("restarted under the runs: %d, owed %q", restarts(mark), owed())
	}
	status(`{"state":"idle","runs":[]}`)
	if !w.e.B.RestartOwedUnits() || restarts(mark) != 1 {
		t.Fatalf("at idle: %d restarts\n%s", restarts(mark), w.text())
	}
	if _, err := os.Lstat(box.RestartOwedFile(w.p)); err == nil {
		t.Errorf("still owed: %q", owed())
	}

	status(twoRuns)
	change("hey")
	if owed() == nil {
		t.Fatal("not owed again")
	}
	w.mustApply(w.desired(`{"extensions": {}}`))
	if !w.run.Called("systemctl --user disable --now "+unit) || owed() != nil {
		t.Errorf("the removal: owed %q\n%s", owed(), w.text())
	}
}
