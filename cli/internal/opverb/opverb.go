// Package opverb holds what a verb that changes the box through a planned operation shares (the extension verbs, the
// project and repository verbs): plan, show the plan, ask, apply with the plan's digest as one step. The web's dialogs
// take the same steps through the same operations.
package opverb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// DoFunc runs an operation for the CLI (the caller's own error words).
type DoFunc func(ctx context.Context, e *cli.Env, name string, args any) (any, error)

// StepArgs: an operation's arguments for a step (ops.StepPlan, ops.StepApply) and its digest.
type StepArgs func(step, digest string) any

// applyStep is the operations' config sync (engine.ApplyLocked when nil); a test seam (SetApplyStep, behind the tag).
var applyStep func(ctx context.Context, b *apply.Box, source string) error

// Do runs an operation for the CLI as the sudo user; its error says why in the operation's words.
func Do(ctx context.Context, e *cli.Env, name string, args any) (any, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Env, d.Apply = &e.Env, applyStep
	return ops.Do(ctx, d, ops.Must(name), args)
}

// DoAsk runs an answer's proposal's operation here (abox ask): args its JSON, the audit line's via "ask", nobody asked
// (as admin op: no prompt, no input), the result as JSON. A result comes back with its error when the operation gave
// both (an apply that failed midway).
func DoAsk(ctx context.Context, e *cli.Env, name string, args json.RawMessage) (json.RawMessage, error) {
	op, ok := ops.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("this abox has no operation %s", name)
	}
	decoded, err := op.Decode(args)
	if err != nil {
		return nil, err
	}
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	d := ops.CLIDeps(ctx, e.Session, p, e.Warnf)
	d.Actor.Ask = true
	env := *e
	env.In, env.Prompt = strings.NewReader(""), sys.NoPrompt{}
	d.Env, d.Apply = &env.Env, applyStep
	res, err := ops.Do(ctx, d, op, decoded)
	if res == nil {
		return nil, err
	}
	raw, merr := json.Marshal(res)
	if merr != nil && err == nil {
		err = merr
	}
	return raw, err
}

// Asked: an apply's question (default yes) or a deletion's (default no), and what a no says.
type Asked struct {
	Question, Declined string
	ByDefault          bool
}

// Ask asks a; Ctrl-C says declined on stderr and exits 130; a no says it.
func Ask(e *cli.Env, a Asked) (bool, error) {
	answer, err := e.Prompt.Ask(a.Question)
	if err != nil {
		if errors.Is(err, sys.ErrInterrupted) {
			fmt.Fprintln(e.Err, a.Declined)
			return false, flow.Exit(130)
		}
		if errors.Is(err, sys.ErrNoTerminal) {
			return false, fmt.Errorf("%w. Add --yes to apply without the question", err)
		}
		return false, err
	}
	if flow.Yes(answer, a.ByDefault) {
		return true, nil
	}
	fmt.Fprintln(e.Out, a.Declined)
	return false, nil
}

// Told is where a verb says what it is about to change and shows the plan: e's output when a question follows (the
// user reads them to answer it), else its details.
func Told(e *cli.Env, asking bool) *cli.Env {
	if asking {
		return e.Shown()
	}
	return e.Logged()
}

// Waiting runs fn under a spinner that leaves no line (a plan, a fetch); fn alone outside a quiet command.
func Waiting(e *cli.Env, words string, fn func() error) error {
	if e.Progress == nil {
		return fn()
	}
	end := e.Progress.Start(words)
	err := fn()
	end(err == nil, "")
	return err
}

// StepWords: a step's words while it runs, its line when done (before what restarted), and when it failed.
type StepWords struct{ Running, Done, Failed string }

// ApplyingConfig: the words of a configuration's apply.
var ApplyingConfig = StepWords{"Applying the configuration", "Applied", "The configuration was not applied"}

// Applying runs an operation's apply as one step, its log the details: "✓ Applied · agentd reloaded". The apply's
// result comes back even when it failed midway.
func Applying(ctx context.Context, e *cli.Env, w StepWords, do DoFunc, name string, args any) (*ops.ConfigApplied, error) {
	var applied *ops.ConfigApplied
	var err error
	e.Step(w.Running, func() (bool, string) {
		var res any
		res, err = do(ctx, e.Logged(), name, args)
		applied, _ = res.(*ops.ConfigApplied)
		if err != nil {
			if applied != nil && len(applied.ExtensionsFailed) > 0 {
				return false, apply.NotAppliedWords(err, applied.ExtensionsFailed)
			}
			return false, w.Failed
		}
		var restarted, reloaded []string
		if applied != nil {
			restarted, reloaded = applied.Restarted, applied.Reloaded
		}
		return true, w.Done + " · " + apply.UnitWords(restarted, reloaded)
	})
	return applied, err
}

// PlanOf runs the plan step; its lines are held back (the apply says them), said only before its error.
func PlanOf(ctx context.Context, e *cli.Env, do DoFunc, name string, args StepArgs) (*ops.Planned, error) {
	var out, errOut bytes.Buffer
	q := *e
	q.Out, q.Err, q.JSON = &out, &errOut, false
	res, err := do(ctx, &q, name, args(ops.StepPlan, ""))
	if err != nil {
		_, _ = e.Err.Write(errOut.Bytes())
		return nil, err
	}
	p, ok := res.(*ops.Planned)
	if !ok || p.Plan == nil {
		return nil, fmt.Errorf("%s: the plan step gave no plan", name)
	}
	return p, nil
}

// ApplyPlanned shows p's plan (on standard output when it asks, else in the details), asks q unless yes, and applies
// with its digest as one step. nil result and no error: declined. kept is said when the apply started and failed (the
// next apply resumes).
func ApplyPlanned(ctx context.Context, e *cli.Env, do DoFunc, name string, args StepArgs, p *ops.Planned, yes bool, q Asked, kept string) (*ops.ConfigApplied, error) {
	if ok, err := ShowAndAsk(ctx, e, p, yes, q); !ok {
		return nil, err
	}
	applied, err := Applying(ctx, e, ApplyingConfig, do, name, args(ops.StepApply, p.Digest))
	if err != nil {
		if applied != nil {
			fmt.Fprintf(e.Err, "abox: %s\n", kept)
		}
		return nil, err
	}
	return applied, nil
}

// ShowAndAsk shows p's plan (on standard output when it asks, else in the details) and asks q unless yes. false and no
// error: declined; a plan that is not valid is shown and refused.
func ShowAndAsk(ctx context.Context, e *cli.Env, p *ops.Planned, yes bool, q Asked) (bool, error) {
	if p.Digest == "" { // why is in the plan: shown
		if err := ShowPlan(ctx, e.Shown(), p.Plan); err != nil {
			return false, err
		}
		return false, errors.New("the edited configuration is not valid, so nothing was changed")
	}
	if err := ShowPlan(ctx, Told(e, !yes), p.Plan); err != nil {
		return false, err
	}
	if yes {
		return true, nil
	}
	return Ask(e, q)
}

// ShowPlan prints p as config sync does.
func ShowPlan(ctx context.Context, e *cli.Env, p *apply.Plan) error {
	paths, err := e.BoxPaths(ctx, true)
	if err != nil {
		return err
	}
	apply.New(ctx, e.Session, paths, e.IsRoot != nil && e.IsRoot()).PrintPlan(p)
	return nil
}

// Change: a configuration verb's change through the box's planned operation (as the web's dialog makes it).
type Change struct {
	Verb string   // the verb's words: "project set"
	Op   string   // its operation: "projects.set"
	Args StepArgs // the operation's arguments for a step
	// Again: the verb's words that apply it without the question, "project set shop --add a/b --yes".
	Again string
	Yes   bool // --yes: no question
	// Hint: the command's start where the refusal is read, Again after it: "" is render.BoxHint (a box's text, which a
	// client's relay rewrites); a verb that runs on the client gives its own, "abox -b lab " (Env.BoxHint).
	Hint string
}

// ApplyQuestion: the question before a configuration verb's apply.
var ApplyQuestion = Asked{Question: "Apply the plan? [Y/n] ", Declined: "nothing was changed", ByDefault: true}

// CanApply: whether c may go on to its plan. With --json and no --yes it is a usage error (--json asks no questions);
// with no terminal and no --yes nothing changes, and the error names the command that applies it.
func CanApply(e *cli.Env, c Change) error {
	switch {
	case c.Yes:
		return nil
	case e.JSON:
		return flow.Usagef("%s --json needs --yes, because --json asks no questions", c.Verb)
	case !cli.CanAsk(e):
		hint := c.Hint
		if hint == "" {
			hint = render.BoxHint
		}
		return fmt.Errorf("Not applied, because there is no terminal to ask. Run %s%s to apply it.", hint, c.Again)
	}
	return nil
}

// Apply plans c through its operation, shows the plan, asks ApplyQuestion (unless c.Yes) and applies it, quiet (one
// step's line). false and no error: declined. Call CanApply first.
func Apply(ctx context.Context, e *cli.Env, c Change) (bool, error) {
	if err := e.Require(cli.NeedRoot, c.Verb); err != nil {
		return false, err
	}
	q, done := e.Quiet()
	var p *ops.Planned
	err := Waiting(q, "Planning the change", func() (err error) {
		p, err = PlanOf(ctx, q, Do, c.Op, c.Args)
		return err
	})
	if err != nil {
		return false, done(err)
	}
	res, err := ApplyPlanned(ctx, q, Do, c.Op, c.Args, p, c.Yes, ApplyQuestion,
		"the change is kept in the admin's file but not applied. Run "+render.BoxHint+"doctor to see why")
	if err = done(err); err != nil {
		return false, err
	}
	return res != nil, nil
}

// ApplyResult plans and applies c (CanApply, then Apply); res (the summary) when it was applied, nothing when declined.
func ApplyResult(ctx context.Context, e *cli.Env, res cli.Result, c Change) (cli.Result, error) {
	if err := CanApply(e, c); err != nil {
		return nil, err
	}
	ok, err := Apply(ctx, e, c)
	if err != nil || !ok {
		return nil, err
	}
	return res, nil
}
