package prompts

import (
	"context"
	"errors"
	"fmt"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/sys"
)

var errNotValid = errors.New("not valid")

var applyLocked = engine.ApplyLocked

type write struct {
	x     *adminfiles.Write
	audit string
	args  map[string]any
	yes   bool
}

// run plans x and shows the plan, asks unless x.yes, then applies it as one step whose log is the details: "✓ Applied ·
// nothing to restart". applied is false on a no; an invalid plan says its problems and returns errNotValid. e is quiet
// (cli.Env.Quiet); held: the prompt's lock if the verb holds it.
func run(ctx context.Context, e *cli.Env, w *adminfiles.PromptsWhere, held *adminfiles.Held, x write) (applied bool, err error) {
	w.NewBox = func(ctx context.Context) (*apply.Box, string, error) {
		return adminfiles.ApplyBox(ctx, &e.Logged().Env, "")
	}
	planned, err := w.Plan(ctx, x.x.Change)
	if err != nil {
		return false, err
	}
	if !planned.Plan.Valid {
		for _, p := range planned.Plan.Problems {
			if p.Path == "" {
				fmt.Fprintln(e.Err, p.Message)
			} else {
				fmt.Fprintf(e.Err, "%s: %s\n", p.Path, p.Message)
			}
		}
		return false, errNotValid
	}
	apply.New(ctx, opverb.Told(e, !x.yes).Session, w.P, false).PrintPlan(planned.Plan)
	if !x.yes {
		answer, err := e.Prompt.Ask("Apply these changes? [Y/n] ")
		if err != nil {
			if errors.Is(err, sys.ErrInterrupted) {
				return false, flow.Exit(130)
			}
			return false, err
		}
		if !flow.Yes(answer, true) {
			return false, nil
		}
	}
	added, removed := x.x.Counts()
	args := map[string]any{"name": x.x.Change.Name, "added": added, "removed": removed}
	for k, v := range x.args {
		args[k] = v
	}
	w.Run = func(ctx context.Context, b *apply.Box, source string) error {
		return e.Audited(ctx, x.audit, args, func() error {
			err := applyLocked(ctx, b, source)
			if err != nil && !b.Started {
				return flow.RefusedWrite(err)
			}
			return err
		})
	}
	e.Step("Applying the configuration", func() (bool, string) {
		var res *adminfiles.PromptsApplied
		if held != nil {
			res, err = w.ApplyHeld(ctx, held, x.x.Change, planned.Digest)
		} else {
			res, err = w.Apply(ctx, x.x.Change, planned.Digest, adminfiles.Holder{})
		}
		if err != nil {
			return false, apply.NotAppliedWords(err, nil)
		}
		return true, "Applied · " + apply.UnitWords(res.Restarted, res.Reloaded)
	})
	if err != nil {
		if exit := adminfiles.StepExit(err); exit != nil {
			return false, exit
		}
		return false, err
	}
	return true, nil
}

type yesRequest struct{ yes bool }

const yesUsage = "apply without asking"

// quiet runs a writing verb's work with e quiet (cli.Env.Quiet).
func quiet(e *cli.Env, work func(q *cli.Env) (cli.Result, error)) (cli.Result, error) {
	q, done := e.Quiet()
	res, err := work(q)
	return res, done(err)
}

func already(err error) (cli.Result, error) {
	var a *adminfiles.Already
	if errors.As(err, &a) {
		return cli.Say("%s", a.Words), nil
	}
	return nil, err
}

func said(applied bool, err error, format string, args ...any) (cli.Result, error) {
	switch {
	case errors.Is(err, errNotValid):
		return nil, flow.Exit(1)
	case err != nil:
		return nil, err
	case !applied:
		return cli.Say("not applied"), nil
	}
	return cli.Say(format, args...), nil
}
