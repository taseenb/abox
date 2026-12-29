package creds

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ops"
)

// set writes one model change as model set does. With -v or --json its lines come as they happen (and under --json
// on stderr); else each change and the apply are one line each (ui.Steps: a spinner while they run), the warnings stay
// visible, and the long lines are held as the details: shown after the error, or when a step failed.
func set(ctx context.Context, e *cli.Env, a ops.ModelSetArgs) (any, error) {
	if e.Verbose || e.JSON {
		return planThenApply(ctx, e, a)
	}
	steps := e.Steps()
	defer steps.Close()
	q := *e
	q.Out, q.Err = e.Details(), steps.Writer(e.Err)
	q.Progress = cli.Progress(steps)
	res, err := planThenApply(ctx, &q, a)
	if err == nil && steps.Failed() {
		e.ShowDetails()
	}
	return res, err
}

// planThenApply holds the plan's lines back (the apply repeats them), then applies with the plan's digest. A
// converted command's plan is a wait (a spinner, no line), its held lines the details when it fails.
func planThenApply(ctx context.Context, e *cli.Env, a ops.ModelSetArgs) (any, error) {
	var out, errOut bytes.Buffer
	quiet := *e
	quiet.Out, quiet.Err, quiet.JSON, quiet.Progress = &out, &errOut, false, nil
	say := func() {
		lines, errs := e.Out, e.Err
		if e.JSON {
			lines = e.Err
		}
		if e.Progress != nil {
			errs = e.Out
		}
		_, _ = lines.Write(out.Bytes())
		_, _ = errs.Write(errOut.Bytes())
	}
	a.Step = ops.StepPlan
	checked := func(bool, string) {}
	if e.Progress != nil {
		checked = e.Progress.Start("Checking the model")
	}
	res, err := do(ctx, &quiet, "model.set", a)
	checked(true, "")
	if err != nil {
		say()
		return nil, err
	}
	p, ok := res.(*ops.Planned)
	if !ok || p.Plan == nil {
		return nil, errors.New("model set got no plan from the box")
	}
	if p.Digest == "" {
		say()
		return nil, fmt.Errorf("the configuration is not valid: %s", ops.ProblemWords(p.Plan.Problems))
	}
	a.Step, a.Digest = ops.StepApply, p.Digest
	return do(ctx, e, "model.set", a)
}
