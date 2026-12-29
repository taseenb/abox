//go:build aboxtesthooks

package task_test

import (
	"strings"
	"testing"
)

// planned: a task at a phase's gate, its plan approved by alice with a gate after each phase.
var planned = map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "waiting", "on": "approval",
	"since": "2026-11-10T11:30:00.000Z", "cost_usd": 3.5, "runs": []string{}, "steers": 0,
	"plan": map[string]any{"stage": "approval", "dir": "plans/5-v2", "url": "https://example.test/o/r/pull/6", "phase": 2, "gates": "phase",
		"phases":   []map[string]any{{"title": "Schema", "done": 2, "total": 2}, {"title": "API \x1b[31mred", "done": 0, "total": 3}},
		"approved": map[string]any{"by": "alice", "at": "2026-11-10T11:40:00.000Z", "budget": 12}}}

func TestTasksShowsThePlan(t *testing.T) {
	agentd(t, []map[string]any{planned}, nil)
	code, out, errOut := run(t, box(t), "tasks", "github:o/r#5")
	want := "  plan    waiting for approval, phase 2 of 2, a gate after each phase\n  folder  plans/5-v2 in https://example.test/o/r/pull/6\n" +
		"  phase 1 Schema (2 of 2)\n  phase 2 API ?[31mred (0 of 3)\n  approved by alice, budget $12.00\n"
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d stderr %q\n got %q\nwant it to hold %q", code, errOut, out, want)
	}
	waiting := map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "waiting", "on": "approval",
		"cost_usd": 1, "runs": []string{}, "steers": 0,
		"plan": map[string]any{"stage": "approval", "dir": "plans/5-v2", "estimate": 12, "phases": []map[string]any{{"title": "Schema", "done": 0, "total": 2}}}}
	agentd(t, []map[string]any{waiting}, nil)
	if _, out, _ := run(t, box(t), "tasks", "github:o/r#5"); !strings.Contains(out, "  plan    waiting for approval\n  folder  plans/5-v2\n  phase 1 Schema (0 of 2)\n  estimate $12\n") {
		t.Errorf("a first approval: %q", out)
	}
}

func TestTasksGoApproves(t *testing.T) {
	answer := map[string]any{"answer": "accepted", "why": "Approved. Phase 1 starts.", "task": view5}
	for _, c := range []struct {
		args []string
		sent string
	}{
		{[]string{"tasks", "go", "o/r#5"}, `{"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`},
		{[]string{"tasks", "go", "o/r#5", "--budget", "300"}, `{"options":{"budget":300},"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`},
		{[]string{"tasks", "go", "o/r#5", "--gates", "phase"}, `{"options":{"gates":"phase"},"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`},
		{[]string{"tasks", "go", "o/r#5", "--change", "0123456789"}, `{"options":{"change":"0123456789"},"task":{"source":"github","thread":"o/r#5"},"verb":"go","via":"cli"}`},
	} {
		sent := agentd(t, []map[string]any{detail}, answer)
		code, out, errOut := run(t, box(t), c.args...)
		if code != 0 || out != "Accepted: Approved. Phase 1 starts.\n" {
			t.Errorf("%v: exit %d stdout %q stderr %q", c.args, code, out, errOut)
		}
		if len(*sent) != 1 || strings.TrimSpace((*sent)[0]) != c.sent {
			t.Errorf("%v: sent %q", c.args, *sent)
		}
	}
	refused := map[string]any{"answer": "refused", "why": "Nothing here waits for approval or answers.", "task": view5}
	agentd(t, []map[string]any{detail}, refused)
	if code, out, _ := run(t, box(t), "tasks", "go", "o/r#5"); code != 1 || out != "Refused: Nothing here waits for approval or answers.\n" {
		t.Errorf("a refusal: exit %d %q", code, out)
	}
	for _, args := range [][]string{{"tasks", "go", "o/r#5", "--budget", "501"}, {"tasks", "go", "o/r#5", "--gates", "all"}, {"tasks", "go", "o/r#5", "--change", "x"}, {"tasks", "go", "a", "b"}} {
		if code, _, _ := run(t, box(t), args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

// A change that waits for approval to push: the list names the wait, the task its files, the note and the approval.
func TestTasksShowsTheChangeThatWaitsForApproval(t *testing.T) {
	held := map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "waiting", "on": "push",
		"cost_usd": 1, "runs": []string{}, "steers": 0, "verbs": []string{"message", "go", "stop"}, "message": "change",
		"push": map[string]any{"id": "0123456789", "at": "2026-12-27T10:00:00.000Z", "note": "The box's credential cannot push these files.",
			"files": []map[string]any{{"repo": "o/r", "paths": []string{"ci/\x1b[31ma.yml"}, "more": 2}, {"repo": "o/web", "paths": []string{"OWNERS"}}}}}
	agentd(t, []map[string]any{held}, nil)
	if _, out, _ := run(t, box(t), "tasks"); !strings.Contains(out, "waiting (for approval to push)") {
		t.Errorf("the list: %q", out)
	}
	code, out, errOut := run(t, box(t), "tasks", "github:o/r#5")
	want := "  Its change touches security-sensitive files. Approve it before abox pushes it.\n  o/r\n  - ci/?[31ma.yml\n  - and 2 more\n  o/web\n  - OWNERS\n" +
		"  The box's credential cannot push these files.\n  A changed CI file can run as soon as abox pushes it, with the repository's secrets.\n" +
		"  To approve: sudo abox tasks go github:o/r#5 --change 0123456789\n"
	if code != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d stderr %q\n got %q\nwant it to hold %q", code, errOut, out, want)
	}
}
