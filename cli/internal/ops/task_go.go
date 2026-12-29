package ops

import (
	"context"
	"regexp"
)

// task.go approves a plan, or a phase's gate, that waits for approval: agentd's control API's `go`, as
// task.resume asks it; or a change that waits for approval to push. agentd refuses it on a task that waits for nothing to approve; only it decides.

func init() {
	register(
		&Op{Name: "task.go", Write: true, Root: true, Timeout: taskTimeout, Decode: strict[TaskGoArgs], Run: typed(taskGo), AuditArgs: taskAudit},
	)
}

// goBudgetMax: an approval's budget is 1 to 500 dollars.
const goBudgetMax = 500

// ChangeID: the id of a change that waits for its push, as agentd makes it.
var ChangeID = regexp.MustCompile(`^[0-9a-f]{10}$`)

// TaskGoArgs: the approval's budget (Budget, 0: the plan's estimate, else the run's cap) and its gates ("phase", or
// none); Change is the id of the change that waits for its push, which the person read.
type TaskGoArgs struct {
	Task   string `json:"task,omitempty"`
	Run    string `json:"run,omitempty"`
	Budget int    `json:"budget,omitempty"`
	Gates  string `json:"gates,omitempty"`
	Change string `json:"change,omitempty"`
}

func taskGo(ctx context.Context, d Deps, a TaskGoArgs) (ControlAnswer, error) {
	if a.Budget < 0 || a.Budget > goBudgetMax {
		return ControlAnswer{}, BadRequest("an approval's budget is a whole number of dollars from 1 to %d", goBudgetMax)
	}
	if a.Gates != "" && a.Gates != "phase" {
		return ControlAnswer{}, BadRequest("gates is phase, or none")
	}
	if a.Change != "" && !ChangeID.MatchString(a.Change) {
		return ControlAnswer{}, BadRequest("change is the id that `abox tasks TASK` shows")
	}
	var options map[string]any
	if a.Budget > 0 || a.Gates != "" || a.Change != "" {
		options = map[string]any{}
		if a.Budget > 0 {
			options["budget"] = a.Budget
		}
		if a.Gates != "" {
			options["gates"] = a.Gates
		}
		if a.Change != "" {
			options["change"] = a.Change
		}
	}
	return control(ctx, d, "go", a.Task, a.Run, "", options)
}

// TaskPlan is a planned task's plan, as agentd shows it: its stage (planning, approval, phases, done), its
// folder and draft, the phase running or next, each phase's title (masked by agentd) and items ticked, the gates, the
// approval, why it is not valid, and its estimate (USD).
type TaskPlan struct {
	Stage    string          `json:"stage"`
	Dir      string          `json:"dir"`
	URL      string          `json:"url,omitempty"`
	Phase    int             `json:"phase,omitempty"`
	Phases   []TaskPlanPhase `json:"phases"`
	Gates    string          `json:"gates,omitempty"`
	Approved *TaskApproval   `json:"approved,omitempty"`
	Invalid  string          `json:"invalid,omitempty"`
	Estimate int             `json:"estimate,omitempty"`
}

type TaskPlanPhase struct {
	Title string `json:"title"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

// TaskApproval: who approved the plan (a source's person id, or admin), when, and the budget set (USD).
type TaskApproval struct {
	By     string  `json:"by"`
	At     string  `json:"at"`
	Budget float64 `json:"budget"`
}
