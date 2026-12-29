//go:build aboxtesthooks

package task_test

import (
	"fmt"
	"strings"
	"testing"
)

var (
	// asked: a task waiting on answers, its log of 22 (two round 1 entries not shown), the explorer answering, chatter
	asked = map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "state": "waiting", "on": "answers",
		"since": "2026-11-10T11:30:00.000Z", "cost_usd": 0.25, "runs": []string{}, "steers": 0, "decisions": 22,
		"round": map[string]any{"n": 2, "open": []int{21, 22}}, "explore": map[string]any{"state": "running", "at": "2026-11-10T11:55:00.000Z"},
		"chatter": []map[string]any{{"by": "bob", "at": "2026-11-10T11:00:00.000Z"}, {"by": "carol\x1b[31m", "at": "2026-11-10T11:50:00.000Z"}}}
	decisionLog = map[string]any{"decisions": logOf(22), "round": map[string]any{"n": 2, "open": []int{21, 22}, "by": "lead"},
		"confirm": []map[string]any{{"n": 20, "now": "SQLite"}}}
)

// logOf: n entries, 1 to n-2 answered (20 revised by alice), the last two open.
func logOf(n int) []map[string]any {
	var out []map[string]any
	for i := 1; i <= n; i++ {
		e := map[string]any{"n": i, "round": 1, "by": "triage", "topic": fmt.Sprintf("Topic %d", i), "question": "q", "recommended": "r"}
		if i <= n-2 {
			e["answer"], e["how"], e["person"], e["at"] = fmt.Sprintf("answer %d", i), "yes", "alice", "2026-11-10T11:40:00.000Z"
		}
		if i > n-2 {
			e["round"], e["by"] = 2, "lead"
		}
		out = append(out, e)
	}
	out[0]["answer"] = "Postgres \x1b[1mbold"
	return out
}

func TestTasksShowsTheDecisionsTheExplorerAndTheChatter(t *testing.T) {
	agentd(t, []map[string]any{asked}, nil)
	code, out, errOut := run(t, box(t), "tasks", "github:o/r#5")
	want := "github:o/r#5\n  state   waiting (on answers) · answering\n  for     30m\n  cost    $0.25\n  steers  0 queued\n\n" +
		"Decisions\n  (2 earlier not shown)\n"
	for i := 3; i <= 20; i++ {
		want += fmt.Sprintf("  %d. Topic %d: answer %d (yes, alice)", i, i, i)
		if i == 20 {
			want += " · change asked: SQLite (waiting for yes or no)"
		}
		want += "\n"
	}
	want += "  21. Topic 21: open\n  22. Topic 22: open\n  round 2: waiting for answers to 21 and 22\n\n" +
		"Read, no action: talk between people\n  carol?[31m  10m\n  bob  1h00m\n"
	if code != 0 || out != want {
		t.Errorf("exit %d stderr %q\n got %q\nwant %q", code, errOut, out, want)
	}
	code, out, _ = run(t, box(t), "tasks")
	if code != 0 || !strings.Contains(out, "waiting (on answers) · answering") {
		t.Errorf("the list: exit %d %q", code, out)
	}
}

func TestTasksShowsAQueuedQuestionAndADoneTaskFollowed(t *testing.T) {
	for _, c := range []struct {
		task map[string]any
		want string
	}{
		{map[string]any{"state": "done", "followed": true}, "  state   done · followed until closed\n"},
		{map[string]any{"state": "done", "followed": true, "explore": map[string]any{"state": "queued", "at": "2026-11-10T11:55:00.000Z"}},
			"  state   done · followed until closed · question queued\n"},
		{map[string]any{"state": "done", "explore": map[string]any{"state": "queued", "at": "2026-11-10T11:55:00.000Z", "capped": true}},
			"  state   done · question waiting for the day's budget\n"},
		{map[string]any{"state": "done"}, "  state   done\n"},
	} {
		task := map[string]any{"key": "github:o/r#5", "source": "github", "thread": "o/r#5", "repo": "o/r", "cost_usd": 0, "runs": []string{}, "steers": 0}
		for k, v := range c.task {
			task[k] = v
		}
		agentd(t, []map[string]any{task}, nil)
		code, out, errOut := run(t, box(t), "tasks", "github:o/r#5")
		if code != 0 || !strings.Contains(out, c.want) || strings.Contains(out, "Decisions") || strings.Contains(out, "talk between") {
			t.Errorf("%v: exit %d stderr %q\n got %q\nwant %q", c.task, code, errOut, out, c.want)
		}
	}
}
