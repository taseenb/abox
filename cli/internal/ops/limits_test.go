package ops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// limits.set: the ranges are the validator's: a plan that is not valid, not a bad request.

func (w *credWorld) limits() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "limits"))))
}

func TestTheLimitsAreSetAndRemoved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)

	a, line := w.ask("config.read", `null`)
	if r := a.Result.(*ConfigRead); !a.OK || len(r.LimitDefaults) != len(box.LimitKeys) ||
		r.LimitDefaults[0].Key != "max_fix_loops" || r.LimitDefaults[5].Default != "auto" {
		t.Fatalf("config.read's defaults: %s", line)
	}

	p := w.plan("limits.set", `{"values":{"max_fix_loops":3},"step":"plan"}`)
	if w.adminText() != adminBefore || len(f.sources) != 0 || !strings.Contains(strings.Join(p.Plan.Diff, "\n"), `"max_fix_loops": 3`) {
		t.Fatalf("the plan wrote, or shows nothing: %+v", p.Plan)
	}
	w.planThenApply("limits.set", `{"values":{"max_fix_loops":3,"max_cost_per_run_usd":2.5,"max_parallel_runs":"auto"}}`)
	if got := w.limits(); got != `{"max_fix_loops":3,"max_cost_per_run_usd":2.5,"max_parallel_runs":"auto"}` {
		t.Fatalf("set: %s", got)
	}
	// null removes a key (the default again); the others keep their place
	w.planThenApply("limits.set", `{"values":{"max_fix_loops":null,"max_parallel_runs":4}}`)
	if got := w.limits(); got != `{"max_cost_per_run_usd":2.5,"max_parallel_runs":4}` {
		t.Fatalf("null: %s", got)
	}

	// a boolean limit: set false, then removed with null
	w.planThenApply("limits.set", `{"values":{"stall_nudge":false,"stall_min":0.5}}`)
	if got := w.limits(); got != `{"max_cost_per_run_usd":2.5,"max_parallel_runs":4,"stall_min":0.5,"stall_nudge":false}` {
		t.Fatalf("a boolean: %s", got)
	}
	w.planThenApply("limits.set", `{"values":{"stall_nudge":null,"stall_min":null}}`)
	if got := w.limits(); got != `{"max_cost_per_run_usd":2.5,"max_parallel_runs":4}` {
		t.Fatalf("a boolean removed: %s", got)
	}

	for _, values := range []string{`{"max_parallel_runs":17}`, `{"max_parallel_runs":"many"}`, `{"max_builders_per_run":0}`,
		`{"max_fix_loops":-1}`, `{"max_cost_per_day_usd":"auto"}`, `{"max_fix_loops":true}`, `{"stall_nudge":"no"}`,
		`{"stall_min":-1}`, `{"max_run_min":true}`} {
		a, line := w.ask("limits.set", `{"values":`+values+`,"step":"plan"}`)
		if !a.OK || a.Result.(*Planned).Plan.Valid || a.Result.(*Planned).Digest != "" || len(a.Result.(*Planned).Plan.Problems) == 0 {
			t.Errorf("%s: %s", values, line)
		}
	}
	for args, kind := range map[string]Kind{
		`{"values":{},"step":"plan"}`:                                                              KindBadRequest,
		`{"values":{"nope":1},"step":"plan"}`:                                                      KindBadRequest,
		`{"values":{"max_fix_loops":[1]},"step":"plan"}`:                                           KindBadRequest,
		`{"values":{"max_fix_loops":{}},"step":"plan"}`:                                            KindBadRequest,
		`{"values":{"max_fix_loops":1},"step":"apply"}`:                                            KindBadRequest,
		`{"values":{"max_fix_loops":1},"step":"apply","digest":"` + strings.Repeat("0", 64) + `"}`: KindConflict,
	} {
		if a, line := w.ask("limits.set", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	all := strings.Join(steps, "\n")
	for _, want := range []string{"limits.set ok limits=max_fix_loops=3 step=plan",
		`limits.set ok limits=max_cost_per_run_usd=2.5,max_fix_loops=3,max_parallel_runs="auto" step=apply`,
		"limits.set ok limits=max_fix_loops=null,max_parallel_runs=4 step=apply",
		"limits.set ok limits=stall_min=0.5,stall_nudge=false step=apply",
		"limits.set refused limits= step=plan"} {
		if !strings.Contains(all, want) {
			t.Errorf("the audit has no %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "nope") {
		t.Errorf("the audit names a key that is not a limit:\n%s", all)
	}
}

// A request's text is never echoed whole: quoted terminal-safe and 64 bytes at most; the audit keeps only the strings
// they can be.
func TestARequestsNamesAreNotEchoed(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	long := strings.Repeat("é", 40) + `\u001b[31m` + strings.Repeat("x", 200)
	a, line := w.ask("limits.set", `{"values":{"`+long+`":1},"step":"plan"}`)
	if a.OK || a.Error.Kind != KindBadRequest || strings.Contains(a.Error.Detail, "\x1b") || strings.Contains(a.Error.Detail, "xxxx") ||
		!strings.HasPrefix(a.Error.Detail, `"`+strings.Repeat("é", 32)+`…" is not a limit`) {
		t.Errorf("%s", line)
	}
	for _, args := range []string{`{"kind":"agent","name":"` + long + `","text":"x","step":"plan"}`,
		`{"kind":"agent\u001b","name":"ok","text":"x","step":"apply\u001b"}`} {
		if a, line := w.ask("harness.files_write", args); a.OK || strings.Contains(a.Error.Detail, "xxxx") ||
			strings.Contains(a.Error.Detail, "\x1b") {
			t.Errorf("%s", line)
		}
	}
	for _, e := range w.audit() {
		for k, v := range e.Args {
			if s := fmt.Sprint(v); strings.Contains(s, "x") && k != "limits" || strings.Contains(s, "\x1b") || strings.Contains(s, "é") {
				t.Errorf("the audit keeps %s=%q", k, s)
			}
		}
	}
}

func TestTheLimitsOfAFileWithout(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	without := strings.Replace(adminBefore, `"limits": {},`, ``, 1)
	if err := os.WriteFile(w.adminFile(), []byte(without), 0o600); err != nil {
		t.Fatal(err)
	}
	w.planThenApply("limits.set", `{"values":{"trail_max_mb":0}}`)
	if got := w.limits(); got != `{"trail_max_mb":0}` {
		t.Fatalf("%s", got)
	}
	broken := strings.Replace(adminBefore, `"limits": {}`, `"limits": 3`, 1)
	if err := os.WriteFile(w.adminFile(), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("limits.set", `{"values":{"trail_max_mb":0},"step":"plan"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("%s", line)
	}
}

func TestTheParallelRunsShowTheServersRestart(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	c := box.ComputeCapacity(box.Machine{Cores: 64, MemTotalBytes: 256 << 30, DiskFreeBytes: 2 << 40}, 0, clitest.Now)
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(box.CapacityFile(w.d.P), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.d.P.Systemd, "abox-opencode.service"), []byte("unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := w.plan("limits.set", `{"values":{"max_parallel_runs":1},"step":"plan"}`)
	if p.Plan.Slots == nil || p.Plan.Slots.To != 1 || p.Plan.Slots.From != c.Slots {
		t.Errorf("the plan: slots %+v (computed %d)", p.Plan.Slots, c.Slots)
	}
	// the server's unit follows the slots: its line says it restarts, and why
	slots := fmt.Sprintf("slots %d to 1", c.Slots)
	if u := p.Plan.Units; len(u) == 0 || u[0].Unit != "abox-opencode.service" || u[0].Action != apply.ActionRestart || !slices.Contains(u[0].Why, slots) {
		t.Errorf("the plan's units: %+v, want the server's restart for %q first", u, slots)
	}
}
