//go:build aboxtesthooks

package testhooks

import (
	"context"
	"errors"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/flow"
)

// The credential operations the suites call: `internal secrets|models -- OP ...` (creds.SuiteOp).
func credCommands() []*cli.Command {
	return []*cli.Command{
		credCommand("secrets", "the installer's credential operations"),
		credCommand("models", "the installer's model wizard"),
	}
}

func credCommand(group, summary string) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", group},
		Args:    "OP [ARGS...]",
		Summary: summary,
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) == 0 {
			return nil, flow.Usagef("internal %s needs an operation", group)
		}
		return nil, notAnAnswer(creds.SuiteOp(ctx, &e.Env, group, args[0], args[1:]))
	})
}

// notAnAnswer: to scripts exit 1 means "no", so an error that prevented an answer exits 2.
func notAnAnswer(err error) error {
	var exit *flow.ExitError
	var usage *flow.UsageError
	if err == nil || errors.As(err, &exit) || errors.As(err, &usage) {
		return err
	}
	return &flow.ExitError{Code: 2, Err: err}
}
