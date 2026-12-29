package ops

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// task.pause and task.resume ask agentd's control API, as task.stop does; task.handoff reads the
// handoffs a task's lead sessions stored (the socket's GET /tasks/KEY/handoffs[/N]).

func init() {
	register(
		&Op{Name: "task.pause", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskArgs], Run: typed(taskPause), AuditArgs: taskAudit},
		&Op{Name: "task.resume", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskResumeArgs], Run: typed(taskResume), AuditArgs: taskAudit},
		&Op{Name: "task.handoff", Root: true, Timeout: taskTimeout, Decode: strict[TaskHandoffArgs], Run: typed(taskHandoff)},
	)
}

// resumeBudgetMax: a resume raises a task's budget by 1 to 100 dollars.
const resumeBudgetMax = 100

// TaskResumeArgs: a resume's direction (Text) and the dollars it adds to the task's budget (Budget, 0: none).
type TaskResumeArgs struct {
	Task   string `json:"task,omitempty"`
	Run    string `json:"run,omitempty"`
	Text   string `json:"text,omitempty"`
	Budget int    `json:"budget,omitempty"`
}

// TaskHandoffArgs names a task and, for one handoff, its number (0: the list).
type TaskHandoffArgs struct {
	Task string `json:"task"`
	N    int    `json:"n,omitempty"`
}

// HandoffLine is a stored handoff as the list shows it: its number (the session's), time, reason, run and the first
// line of its goal.
type HandoffLine struct {
	N      int    `json:"n"`
	At     string `json:"at"`
	Reason string `json:"reason"`
	Run    string `json:"run"`
	Goal   string `json:"goal"`
}

// HandoffFields are a handoff's fields, masked when agentd stored them: Goal is text, the others lists of text.
type HandoffFields struct {
	Goal       string   `json:"goal"`
	Done       []string `json:"done"`
	Next       []string `json:"next"`
	Decisions  []string `json:"decisions,omitempty"`
	Findings   []string `json:"findings,omitempty"`
	Pitfalls   []string `json:"pitfalls,omitempty"`
	Checks     []string `json:"checks,omitempty"`
	Questions  []string `json:"questions,omitempty"`
	Donts      []string `json:"donts,omitempty"`
	Unfinished []string `json:"unfinished,omitempty"`
}

// StoredHandoff is one handoff, every field.
type StoredHandoff struct {
	N       int           `json:"n"`
	Session int           `json:"session"`
	At      string        `json:"at"`
	Run     string        `json:"run"`
	Reason  string        `json:"reason"`
	Fields  HandoffFields `json:"fields"`
}

// TaskHandoffs is task.handoff's answer: the list without a number, the one handoff with it.
type TaskHandoffs struct {
	Handoffs []HandoffLine  `json:"handoffs,omitempty"`
	Handoff  *StoredHandoff `json:"handoff,omitempty"`
}

func taskPause(ctx context.Context, d Deps, a TaskArgs) (ControlAnswer, error) {
	return control(ctx, d, "pause", a.Task, a.Run, "", nil)
}

func taskResume(ctx context.Context, d Deps, a TaskResumeArgs) (ControlAnswer, error) {
	if a.Budget < 0 || a.Budget > resumeBudgetMax {
		return ControlAnswer{}, BadRequest("a resume's budget is a whole number of dollars from 1 to %d", resumeBudgetMax)
	}
	var options map[string]any
	if a.Budget > 0 {
		options = map[string]any{"budget": a.Budget}
	}
	return control(ctx, d, "resume", a.Task, a.Run, a.Text, options)
}

func taskHandoff(ctx context.Context, _ Deps, a TaskHandoffArgs) (TaskHandoffs, error) {
	if !taskKey.MatchString(a.Task) {
		return TaskHandoffs{}, BadRequest("TASK is SOURCE:THREAD: the source's id, a colon and the thread")
	}
	if a.N < 0 || a.N > 999999 {
		return TaskHandoffs{}, BadRequest("a handoff's number is a whole number from 1")
	}
	path := "/tasks/" + url.PathEscape(a.Task) + "/handoffs"
	if a.N > 0 {
		path += "/" + strconv.Itoa(a.N)
	}
	var out TaskHandoffs
	if err := controlCall(ctx, http.MethodGet, path, nil, &out); err != nil {
		return TaskHandoffs{}, err
	}
	if a.N == 0 && out.Handoffs == nil {
		out.Handoffs = []HandoffLine{}
	}
	if a.N > 0 && out.Handoff == nil {
		return TaskHandoffs{}, Refused("the task has no handoff %d", a.N)
	}
	return out, nil
}
