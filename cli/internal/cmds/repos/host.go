package repos

import (
	"context"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// `abox repos host`: the box's connection to its repository host, whichever extension provides it (repoflow.HostView,
// as root): the mode, who the box acts as, the credential, and one row per configured repository.
func hostCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"repos", "host"},
		Summary:  "show the repository host and each repository's access",
		Examples: []string{"abox -b my-box repos host"},
		Where:    cli.OnBox,
		Remote:   cli.RemotePassthrough,
		Needs:    cli.NeedRoot,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("repos host takes no arguments, got %q", args[0])
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		s, err := repoflow.HostView(ctx, &e.Env, p)
		if err != nil {
			return nil, err
		}
		return s, nil
	})
}
