// Package task holds `abox tasks`, `abox stop`, `abox retry`, `abox steer`, `abox pause` and `abox resume`: they read
// and act on agentd's tasks through its control socket (the ops task.*), on the box as root.
package task

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/lane"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry) {
	reg.Add(tasksCommand(), stopCommand(), retryCommand(), steerCommand(), pauseCommand(), resumeCommand(), goCommand())
}

// Tasks is the task list.
type Tasks struct {
	ops.TaskList
	// runs are the runs in flight by id, for the lanes a terminal shows; --json does not have them.
	runs map[string]box.RunStatus
}

func (t Tasks) Human(w io.Writer, r *render.Renderer) { t.Paint(w, r, ui.Paint{Plain: true}) }

// Paint writes the table, and on a terminal wide enough each running task's lane (internal/lane).
func (t Tasks) Paint(w io.Writer, r *render.Renderer, p ui.Paint) {
	if len(t.Tasks) == 0 {
		fmt.Fprintln(w, "No tasks.")
		return
	}
	lanes := make([]string, len(t.Tasks))
	width, drawn := 0, false
	if r != nil && r.Terminal && r.Width >= lane.MinColumns {
		for i, task := range t.Tasks {
			lanes[i] = t.lane(task, p)
			drawn = drawn || lanes[i] != ""
		}
	}
	table := ui.Table{Columns: []ui.Column{{Title: "TASK"}, {Title: "STATE"}}}
	if drawn {
		width = r.Width
		table.Columns = append(table.Columns, ui.Column{Title: "LANE", Priority: 1})
	}
	table.Columns = append(table.Columns, ui.Column{Title: "COST"}, ui.Column{Title: "FOR"})
	for i, task := range t.Tasks {
		cells := []string{render.Line(task.Key), stateLine(task)}
		if drawn {
			cells = append(cells, lanes[i])
		}
		table.Row(append(cells, render.USD(task.CostUSD), r.Age(task.Since))...)
	}
	_, _ = io.WriteString(w, table.Render(width, p))
}

// lane is the row of the task's run in flight, or of the question the explorer answers ("": neither).
func (t Tasks) lane(task ops.TaskDetail, p ui.Paint) string {
	if run, ok := t.runs[task.RunID]; ok && task.RunID != "" {
		return lane.Of(run).Row(p)
	}
	if task.Explore != nil && task.Explore.State == "running" {
		return lane.Question().Row(p)
	}
	return ""
}

// stateOf: the state, its phase or what it waits on, a queued task's place.
func stateOf(v ops.TaskView) string {
	words := v.State
	switch {
	case v.Phase != "":
		words += " (" + v.Phase + ")"
	case v.On == "push":
		words += " (for approval to push)"
	case v.On != "":
		words += " (on " + v.On + ")"
	case v.Position > 0:
		words += fmt.Sprintf(" (#%d)", v.Position)
	}
	return render.Line(words)
}

// Task is one task with its runs, newest first, its handoffs and its decision log.
type Task struct {
	ops.TaskDetail
	RunList     []RunLine          `json:"run_list"`
	HandoffList []ops.HandoffLine  `json:"handoff_list,omitempty"`
	DecisionLog *ops.TaskDecisions `json:"decision_log,omitempty"`
}

// RunLine is one of a task's runs, as the ledger says.
type RunLine struct {
	ID      string  `json:"id"`
	Phase   string  `json:"phase"`
	Outcome string  `json:"outcome"`
	CostUSD *string `json:"cost_usd,omitempty"`
}

func (t Task) Human(w io.Writer, r *render.Renderer) {
	fmt.Fprintf(w, "%s\n", render.Line(t.Key))
	fmt.Fprintf(w, "  state   %s\n", stateLine(t.TaskDetail))
	if age := r.Age(t.Since); age != "" {
		fmt.Fprintf(w, "  for     %s\n", age)
	}
	fmt.Fprintf(w, "  cost    %s\n", render.USD(t.CostUSD))
	writeLongRun(w, t.TaskView)
	fmt.Fprintf(w, "  steers  %d queued\n", t.Steers)
	for _, k := range t.Kept {
		fmt.Fprintf(w, "  kept    %s on %s (from %s)\n", render.Line(k.Repo), render.Line(k.Branch), render.Line(k.Base))
	}
	writePlan(w, t.Plan)
	writePush(w, t.Key, t.Push)
	if len(t.RunList) > 0 {
		fmt.Fprintln(w)
		table := render.Table{Indent: "  "}
		table.Row("RUN", "PHASE", "OUTCOME", "COST")
		for _, run := range t.RunList {
			cost := "-"
			if run.CostUSD != nil {
				cost = render.USDString(*run.CostUSD)
			}
			table.Row(run.ID, render.Line(run.Phase), render.Line(run.Outcome), cost)
		}
		_ = table.Write(w)
	}
	writeHandoffs(w, r, t.HandoffList)
	writeDecisions(w, t.DecisionLog)
	writeChatter(w, r, t.Chatter)
}

type tasksRequest struct {
	handoff int
}

func tasksCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:     []string{"tasks"},
		Args:     "[TASK]",
		Summary:  "list the tasks, or show one task",
		Long:     "TASK is SOURCE:THREAD, a unique thread, or a run id.",
		Examples: []string{"sudo abox tasks acme/api#12"},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteInteractive,
	}, func(fs *flag.FlagSet, r *tasksRequest) {
		fs.IntVar(&r.handoff, "handoff", 0, "print handoff `N`")
	}, func(ctx context.Context, e *cli.Env, r *tasksRequest, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("tasks takes at most one TASK")
		}
		if r.handoff < 0 || (r.handoff > 0 && len(args) == 0) {
			return nil, flow.Usagef("--handoff takes a TASK and a number from 1")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
		res, err := ops.Do(ctx, d, ops.Must("task.list"), ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		list := res.(ops.TaskList)
		if len(args) == 0 {
			tasks := Tasks{TaskList: list, runs: map[string]box.RunStatus{}}
			if doc := ops.ReadStatus(p); doc != nil {
				for _, run := range doc.Runs {
					tasks.runs[run.RunID] = run
				}
			}
			return tasks, nil
		}
		key, err := keyOf(list, args[0])
		if err != nil {
			return nil, err
		}
		if r.handoff > 0 {
			res, err = ops.Do(ctx, d, ops.Must("task.handoff"), ops.TaskHandoffArgs{Task: key, N: r.handoff})
			if err != nil {
				return nil, err
			}
			return Handoff{Task: key, StoredHandoff: *res.(ops.TaskHandoffs).Handoff}, nil
		}
		res, err = ops.Do(ctx, d, ops.Must("task.show"), ops.TaskShowArgs{Task: key})
		if err != nil {
			return nil, err
		}
		detail := res.(ops.TaskDetail)
		out := Task{TaskDetail: detail, RunList: runsOf(p, detail, e.Now())}
		if detail.Handoffs > 0 {
			res, err = ops.Do(ctx, d, ops.Must("task.handoff"), ops.TaskHandoffArgs{Task: key})
			if err != nil {
				return nil, err
			}
			out.HandoffList = res.(ops.TaskHandoffs).Handoffs
		}
		if detail.Decisions > 0 {
			res, err = ops.Do(ctx, d, ops.Must("task.decisions"), ops.TaskShowArgs{Task: key})
			if err != nil {
				return nil, err
			}
			log := res.(ops.TaskDecisions)
			out.DecisionLog = &log
		}
		return out, nil
	})
}

// keyOf: the task arg names in list (its key, its thread when one task has it, a run of it, full or its last 8 hex
// digits), else arg as given.
func keyOf(list ops.TaskList, arg string) (string, error) {
	if ops.IsRunID(arg) || ops.IsShortRun(arg) {
		run, err := ops.ResolveRun(arg, list.RunIDs())
		if err != nil {
			return "", err
		}
		for _, t := range list.Tasks {
			if t.RunID == run || slices.Contains(t.Runs, run) {
				return t.Key, nil
			}
		}
		return "", ops.Refused("no task has the run %s. Run abox tasks to list them", render.Line(arg))
	}
	return taskNamed(list, arg)
}

// taskNamed: a task's key, or the key of the one task whose thread is arg.
func taskNamed(list ops.TaskList, arg string) (string, error) {
	var matches []string
	for _, t := range list.Tasks {
		if t.Key == arg {
			return arg, nil
		}
		if t.Thread == arg {
			matches = append(matches, t.Key)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return "", ops.Refused("%d tasks have the thread %s: %s. Name one as SOURCE:THREAD", len(matches), render.Line(arg), render.Line(strings.Join(matches, ", ")))
	case strings.Contains(arg, ":"):
		return arg, nil
	}
	return "", ops.Refused("no task has the thread %s. Run abox tasks to list them", render.Line(arg))
}

// runsOf: the task's runs from the ledger (its tail), newest first; a run the ledger does not hold is left out.
func runsOf(p box.Paths, t ops.TaskDetail, now time.Time) []RunLine {
	ids := slices.Clone(t.Runs)
	if t.RunID != "" && !slices.Contains(ids, t.RunID) {
		ids = append(ids, t.RunID)
	}
	if len(ids) == 0 {
		return nil
	}
	h, err := sys.OpenHome(p.Home, -1, -1)
	if err != nil {
		return nil
	}
	defer func() { _ = h.Close() }()
	var read int64
	data, err := h.ReadRegularTail(box.LedgerFile(p), box.LedgerBlock, box.LedgerLimit, func(block []byte) bool {
		read += int64(len(block))
		return read+box.LedgerBlock > box.LedgerLimit
	})
	if err != nil {
		return nil
	}
	var out []RunLine
	for _, s := range box.SummarizeOf(data, box.RunFilter{}, now) {
		if !slices.Contains(ids, s.RunID) {
			continue
		}
		line := RunLine{ID: s.RunID, Phase: s.Kind, Outcome: box.Text(s.Outcome)}
		if s.RunID == t.RunID && t.Phase != "" {
			line.Phase = t.Phase
		}
		if line.Outcome == "" {
			line.Outcome = "running"
		}
		if s.CostUSD != nil {
			cost := s.CostUSD.String()
			line.CostUSD = &cost
		}
		out = append(out, line)
	}
	slices.Reverse(out)
	return out
}
