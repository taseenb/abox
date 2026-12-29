package task

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// `abox stop|retry|steer|pause|resume TASK` ask agentd's control API (the ops task.stop, task.retry, task.steer,
// task.pause, task.resume) and print its answer in one line: accepted, queued or refused, and why. A refusal exits 1.

// Controlled is agentd's answer.
type Controlled struct {
	ops.ControlAnswer
}

func (c Controlled) Human(w io.Writer, _ *render.Renderer) {
	answer := strings.ToUpper(c.Answer[:1]) + c.Answer[1:]
	switch c.Applied {
	case "now":
		answer += " (applied now)"
	case "after-step":
		answer += " (for after this step)"
	}
	fmt.Fprintf(w, "%s: %s\n", answer, render.Line(c.Why))
}

func (c Controlled) ExitCode() int {
	if c.Answer == "refused" {
		return 1
	}
	return 0
}

type controlRequest struct {
	message string
	budget  int
	gates   string
	change  string
}

func stopCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"stop"},
		Args:     "[TASK]",
		Summary:  "stop a task",
		Long:     "Its work is kept for a retry.",
		Examples: []string{"sudo abox stop acme/api#12"},
	}, nil, func(target ops.TaskArgs, _ []string, _ *controlRequest) (string, any) {
		return "task.stop", target
	})
}

func retryCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"retry"},
		Args:     "[TASK]",
		Summary:  "retry a blocked or stopped task",
		Long:     "A correction if abox's change is open, else a new triage. Refused when the day's budget is spent.",
		Examples: []string{`sudo abox retry acme/api#12 --message "use the v2 API"`},
	}, func(fs *flag.FlagSet, r *controlRequest) {
		fs.StringVar(&r.message, "message", "", "direct the retry with `TEXT`")
	}, func(target ops.TaskArgs, _ []string, r *controlRequest) (string, any) {
		return "task.retry", ops.TaskRetryArgs{Task: target.Task, Run: target.Run, Message: r.message}
	})
}

func steerCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"steer"},
		Args:     "TASK TEXT",
		Summary:  "send a message to a task's agent",
		Long:     "The agent reads it at its next step, or after it.",
		Examples: []string{`sudo abox steer acme/api#12 "add a test"`},
	}, nil, func(target ops.TaskArgs, args []string, _ *controlRequest) (string, any) {
		return "task.steer", ops.TaskSteerArgs{Task: target.Task, Run: target.Run, Text: strings.Join(args, " ")}
	})
}

func pauseCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"pause"},
		Args:     "[TASK]",
		Summary:  "pause a task",
		Long:     "Its work is kept for a resume.",
		Examples: []string{"sudo abox pause acme/api#12"},
	}, nil, func(target ops.TaskArgs, _ []string, _ *controlRequest) (string, any) {
		return "task.pause", target
	})
}

func resumeCommand() *cli.Command {
	return controlCommand(cli.Spec{
		Path:     []string{"resume"},
		Args:     "[TASK] [TEXT]",
		Summary:  "resume a paused or out-of-budget task",
		Long:     "TEXT is a new direction.",
		Examples: []string{`sudo abox resume acme/api#12 --budget 5`},
	}, func(fs *flag.FlagSet, r *controlRequest) {
		fs.IntVar(&r.budget, "budget", 0, "add `N` dollars (1 to 100) to its budget")
	}, func(target ops.TaskArgs, args []string, r *controlRequest) (string, any) {
		return "task.resume", ops.TaskResumeArgs{Task: target.Task, Run: target.Run, Text: strings.Join(args, " "), Budget: r.budget}
	})
}

// controlCommand: a verb on TASK (args[0], or chosen on a terminal); request names its op and arguments, given the
// task and the words after it.
func controlCommand(spec cli.Spec, declare func(*flag.FlagSet, *controlRequest),
	request func(ops.TaskArgs, []string, *controlRequest) (string, any)) *cli.Command {
	spec.Where, spec.Needs, spec.Remote = cli.OnBox, cli.NeedRoot|cli.NeedInstalled, cli.RemoteInteractive
	verb := spec.Path[len(spec.Path)-1]
	steer, resume, approve := verb == "steer", verb == "resume", verb == "go"
	if declare == nil {
		declare = func(*flag.FlagSet, *controlRequest) {}
	}
	return cli.Define(spec, declare, func(ctx context.Context, e *cli.Env, r *controlRequest, args []string) (cli.Result, error) {
		usage := flow.Usagef("%s needs one TASK", verb)
		if steer {
			usage = flow.Usagef("steer needs a TASK and a TEXT")
		}
		if (!steer && !resume && len(args) > 1) || (steer && len(args) < 2) {
			return nil, usage
		}
		if resume && (r.budget < 0 || r.budget > 100) {
			return nil, flow.Usagef("--budget is a whole number of dollars from 1 to 100")
		}
		if approve && (r.budget < 0 || r.budget > 500 || (r.gates != "" && r.gates != "phase")) {
			return nil, flow.Usagef("--budget is a whole number of dollars from 1 to 500; --gates is phase")
		}
		if r.change != "" && !ops.ChangeID.MatchString(r.change) {
			return nil, flow.Usagef("--change is the id that `abox tasks TASK` shows")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
		var list *ops.TaskList
		tasks := func() (ops.TaskList, error) {
			if list == nil {
				res, err := ops.Do(ctx, d, ops.Must("task.list"), ops.NoArgs{})
				if err != nil {
					return ops.TaskList{}, err
				}
				l := res.(ops.TaskList)
				list = &l
			}
			return *list, nil
		}
		arg, err := cli.Need(ctx, e, args, 0, "task", usage, func() ([]ui.Item, error) {
			l, err := tasks()
			if err != nil {
				return nil, err
			}
			items := make([]ui.Item, 0, len(l.Tasks))
			for _, t := range l.Tasks {
				items = append(items, ui.Item{Name: t.Key, Note: stateOf(t.TaskView)})
			}
			return items, nil
		})
		if err != nil {
			return nil, err
		}
		target := ops.TaskArgs{Run: arg}
		if !ops.IsRunID(arg) {
			l, err := tasks()
			if err != nil {
				return nil, err
			}
			if ops.IsShortRun(arg) {
				// a run's last 8 hex digits: agentd is sent the full id of the one task run that ends with them
				if target.Run, err = ops.ResolveRun(arg, l.RunIDs()); err != nil {
					return refusedOf(err)
				}
			} else {
				if target.Task, err = taskNamed(l, arg); err != nil {
					return refusedOf(err)
				}
				target.Run = ""
			}
		}
		var rest []string
		if len(args) > 1 {
			rest = args[1:]
		}
		op, opArgs := request(target, rest, r)
		res, err := ops.Do(ctx, d, ops.Must(op), opArgs)
		if err != nil {
			return refusedOf(err)
		}
		return Controlled{ControlAnswer: res.(ops.ControlAnswer)}, nil
	})
}

// refusedOf: a refusal is the answer shown (exit 1); any other error stays the error.
func refusedOf(err error) (cli.Result, error) {
	if ops.KindOf(err) == ops.KindRefused {
		return Controlled{ControlAnswer: ops.ControlAnswer{Answer: "refused", Why: err.Error()}}, nil
	}
	return nil, err
}
