package config

import (
	"context"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
)

// restartOwedCommand is the hidden `abox restart-owed` (abox-restart-owed.service), started when agentd says it has no
// run in flight. A hidden verb because a release has no `internal` command. It trusts no idle signal: it restarts what
// the owed file lists only if status.json shows no run in flight.
func restartOwedCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"restart-owed"},
		Summary: "(run by abox-restart-owed.service) restart the units owed a restart once no run is in flight",
		Where:   cli.Anywhere,
		Needs:   cli.NeedRoot,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("restart-owed takes no arguments")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		return nil, engine.RestartOwed(ctx, apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot()))
	})
}
