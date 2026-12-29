//go:build aboxtesthooks

package task_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/task"
)

var (
	// long: a task in its third session, with a budget, two handoffs kept
	long = map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "working", "phase": "building",
		"run_id": newRun, "since": "2026-11-10T11:30:00.000Z", "cost_usd": 0.25, "runs": []string{}, "steers": 0,
		"session": map[string]any{"n": 3, "tokens": 182_400, "point": 300_000}, "budget": map[string]any{"limit_usd": 12, "spent_usd": 2.04}, "handoffs": 2}
	handoffs = []map[string]any{
		{"n": 1, "at": "2026-11-10T11:00:00.000Z", "reason": "point", "run": oldRun, "goal": "Add the v2 API"},
		{"n": 2, "at": "2026-11-10T11:50:00.000Z", "reason": "pause", "run": newRun, "goal": "Add the v2 API, \x1b[31mred"},
	}
	handoff = map[string]any{"n": 2, "session": 2, "at": "2026-11-10T11:50:00.000Z", "run": newRun, "reason": "pause",
		"fields": map[string]any{"goal": "Add the v2 API.\nDone means the tests pass.", "done": []string{"the routes"}, "next": []string{"the docs", "two\nlines"},
			"checks": []string{"go test ./..."}, "donts": []string{"no new deps"}}}
)

func TestPauseAndResumePrintTheAnswer(t *testing.T) {
	answer := func(kind, why string) map[string]any {
		return map[string]any{"answer": kind, "why": why, "task": view5}
	}
	for _, c := range []struct {
		args   []string
		answer map[string]any
		code   int
		out    string
		sent   string
	}{
		{[]string{"pause", "o/r#5"}, answer("accepted", "The agent hands off, then the task pauses."), 0, "Accepted: The agent hands off, then the task pauses.\n",
			`{"task":{"source":"github","thread":"o/r#5"},"verb":"pause","via":"cli"}`},
		{[]string{"resume", "o/r#5", "add", "a", "test", "--budget", "10"}, answer("queued", "agentd is busy. It acts on this at its next tick, unless it restarts first."), 0,
			"Queued: agentd is busy. It acts on this at its next tick, unless it restarts first.\n",
			`{"options":{"budget":10},"task":{"source":"github","thread":"o/r#5"},"text":"add a test","verb":"resume","via":"cli"}`},
		{[]string{"resume", newRun}, answer("refused", "The task is not paused. Use stop."), 1, "Refused: The task is not paused. Use stop.\n",
			`{"task":{"run":"` + newRun + `"},"verb":"resume","via":"cli"}`},
	} {
		sent := agentd(t, []map[string]any{detail}, c.answer)
		code, out, errOut := run(t, box(t), c.args...)
		if code != c.code || out != c.out {
			t.Errorf("%v: exit %d stdout %q stderr %q", c.args, code, out, errOut)
		}
		if len(*sent) != 1 || strings.TrimSpace((*sent)[0]) != c.sent {
			t.Errorf("%v: sent %q", c.args, *sent)
		}
	}
	for _, args := range [][]string{{"resume", "o/r#5", "--budget", "101"}, {"pause", "a", "b"}} {
		if code, _, _ := run(t, box(t), args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestTasksShowsTheSessionTheBudgetAndTheHandoffs(t *testing.T) {
	agentd(t, []map[string]any{long}, nil)
	code, out, errOut := run(t, box(t), "tasks", "github:o/r#5")
	want := "github:o/r#5\n  state   working (building)\n  for     30m\n  cost    $0.25\n  session 3 · 182k of 300k\n  budget  $2.04 of $12.00\n" +
		"  steers  0 queued\n\n  RUN                         PHASE     OUTCOME  COST\n  " + newRun + "  building  running  -\n\n" +
		"  HANDOFF  AGE    REASON  RUN                         GOAL\n" +
		"  2        10m    pause   " + newRun + "  Add the v2 API, ?[31mred\n" +
		"  1        1h00m  point   " + oldRun + "  Add the v2 API\n"
	if code != 0 || out != want {
		t.Errorf("exit %d stderr %q\n got %q\nwant %q", code, errOut, out, want)
	}
}

func TestTasksHandoffPrintsOneFieldByField(t *testing.T) {
	agentd(t, []map[string]any{detail}, nil)
	code, out, errOut := run(t, box(t), "tasks", "o/r#5", "--handoff", "2")
	want := "Handoff 2 of github:o/r#5\n  session  2\n  time     2026-11-10T11:50:00.000Z\n  run      " + newRun + "\n  reason   pause\n\n" +
		"Goal\n  Add the v2 API.\n  Done means the tests pass.\n\nDone\n  - the routes\n\nNext\n  - the docs\n  - two lines\n\n" +
		"Checks\n  - go test ./...\n\nDon'ts\n  - no new deps\n"
	if code != 0 || out != want {
		t.Errorf("exit %d stderr %q\n got %q\nwant %q", code, errOut, out, want)
	}
	if code, _, errOut := run(t, box(t), "tasks", "--handoff", "2"); code != 2 || !strings.Contains(errOut, "--handoff takes a TASK") {
		t.Errorf("no TASK: exit %d %q", code, errOut)
	}
}

// With no TASK on a terminal, pause and resume offer the tasks; the choice goes on as the word would.
func TestPauseAndResumeOfferTheTasksOnATerminal(t *testing.T) {
	for _, verb := range []string{"pause", "resume"} {
		sent := agentd(t, []map[string]any{detail}, map[string]any{"answer": "accepted", "why": "Done.", "task": view5})
		h := clitest.New(map[string]string{"ABOX_ROOT": box(t), "ABOX_TEST": "1"})
		h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader("\r")
		reg := cli.NewRegistry()
		task.Register(reg)
		code := h.Run(reg, verb)
		if code != 0 || h.Out.String() != "Accepted: Done.\n" || !strings.Contains(h.Err.String(), "Which task?") {
			t.Errorf("%s: exit %d stdout %q stderr %q", verb, code, h.Out.String(), h.Err.String())
		}
		if len(*sent) != 1 || !strings.Contains((*sent)[0], `"verb":"`+verb+`"`) || !strings.Contains((*sent)[0], `"thread":"o/r#5"`) {
			t.Errorf("%s: sent %q", verb, *sent)
		}
	}
}
