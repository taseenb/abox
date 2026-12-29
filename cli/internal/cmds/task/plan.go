package task

import (
	"flag"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
)

// A planned task's plan in `abox tasks TASK`, and `abox tasks go TASK` (the op task.go): a person's approval of a plan,
// of a phase's gate, or of a change's push, that waits for it. agentd refuses it on a task that waits for nothing.

var planStages = map[string]string{
	"planning": "being written",
	"approval": "waiting for approval",
	"phases":   "in its phases",
	"done":     "done",
}

// writePlan: the plan's stage, its folder and draft, each phase's items ticked, the gates, the approval or estimate.
func writePlan(w io.Writer, p *ops.TaskPlan) {
	if p == nil {
		return
	}
	stage, ok := planStages[p.Stage]
	if !ok {
		stage = p.Stage
	}
	if p.Phase > 0 && p.Approved != nil && p.Stage != "done" {
		stage += fmt.Sprintf(", phase %d of %d", p.Phase, len(p.Phases))
	}
	if p.Gates == "phase" {
		stage += ", a gate after each phase"
	}
	fmt.Fprintf(w, "  plan    %s\n", render.Line(stage))
	where := p.Dir
	if p.URL != "" {
		where += " in " + p.URL
	}
	fmt.Fprintf(w, "  folder  %s\n", render.Line(where))
	if p.Invalid != "" {
		fmt.Fprintf(w, "  invalid %s\n", render.Line(p.Invalid))
	}
	for i, phase := range p.Phases {
		fmt.Fprintf(w, "  phase %d %s (%d of %d)\n", i+1, render.Line(phase.Title), phase.Done, phase.Total)
	}
	switch {
	case p.Approved != nil:
		fmt.Fprintf(w, "  approved by %s, budget %s\n", render.Line(p.Approved.By), render.USD(p.Approved.Budget))
	case p.Estimate > 0:
		fmt.Fprintf(w, "  estimate $%d\n", p.Estimate)
	}
}

func goCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"tasks", "go"},
		Args:     "[TASK]",
		Summary:  "approve a plan, push or recommended answers",
		Examples: []string{"sudo abox tasks go acme/api#12 --budget 20"},
	}, func(fs *flag.FlagSet, r *controlRequest) {
		fs.IntVar(&r.budget, "budget", 0, "`N` dollars (1-500)")
		fs.StringVar(&r.gates, "gates", "", "approve each `phase`")
		fs.StringVar(&r.change, "change", "", "push change `ID`")
	}, func(target ops.TaskArgs, _ []string, r *controlRequest) (string, any) {
		return "task.go", ops.TaskGoArgs{Task: target.Task, Run: target.Run, Budget: r.budget, Gates: r.gates, Change: r.change}
	})
}
