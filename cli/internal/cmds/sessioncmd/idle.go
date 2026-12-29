package sessioncmd

import (
	"context"
	"flag"
	"fmt"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/session"
)

// idleCommand is the hidden `abox session idle --harness ID`, run as root by the person's server's idle timer
// (session.IdleTimer, every session.IdleTick): it stops the server once no session has been open for session.IdleWindow.
// A hidden verb because a release has no `internal` command.
func idleCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"session", "idle"},
		Args:    "--harness ID",
		Summary: "(run by the person's server's idle timer) stop the server once no session has been open for an hour",
		Where:   cli.Anywhere,
		Needs:   cli.NeedRoot,
		Hidden:  true,
		NoJSON:  true,
	}, func(fs *flag.FlagSet, r *idleRequest) {
		fs.StringVar(&r.harness, "harness", "", "the harness's `ID`")
	}, func(ctx context.Context, e *cli.Env, r *idleRequest, args []string) (cli.Result, error) {
		id, err := IdleHarness(r.harness, args)
		if err != nil {
			return nil, err
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		st, since, err := session.Idle(ctx, session.Deps{FS: e.Session.FS, Run: e.Runner, Now: e.Now}, p, id)
		fmt.Fprintln(e.Out, session.IdleLine(id, st, since))
		return nil, err
	})
}

type idleRequest struct{ harness string }

// IdleHarness: the verb's harness, a harness's id given with --harness, and no other word.
func IdleHarness(harness string, args []string) (string, error) {
	if len(args) != 0 || harness == "" {
		return "", flow.Usagef("abox session idle takes --harness ID alone")
	}
	if !ext.IsID(harness) {
		return "", flow.Usagef("abox session idle: %q is no harness id", harness)
	}
	return harness, nil
}
