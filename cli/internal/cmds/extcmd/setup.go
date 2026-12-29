package extcmd

import (
	"context"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/ui"
)

// `abox ext setup ID` walks the extension's declared setup (extsetup): from a client over ssh (-b BOX), or on the box
// itself as root. The forms are asked on this machine, a secret file is read here and reaches the box on standard input
// only.

// setupAsk: the forms' asker (nil: cli.Form on the terminal); a test's scripted answers.
var setupAsk func(ctx context.Context, e *cli.Env, title string, fields ...ui.Field) error

func setupCommand(client *remote.Client) *cli.Command {
	return cli.Simple(cli.Spec{
		Path:     []string{"ext", "setup"},
		Args:     "ID",
		Summary:  "walk an installed extension's guided setup",
		Examples: []string{"abox -b my-box ext setup my-ext"},
		Where:    cli.OnBox,
		Remote:   cli.RemoteLocal,
		BoxForm:  true,
		NoJSON:   true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 1 || !ext.IsID(args[0]) {
			return nil, flow.Usagef("ext setup takes one extension's id")
		}
		target, err := setupcli.Target(e, client, "ext setup")
		if err != nil {
			return nil, err
		}
		b := &setupcli.Box{Client: client, Env: e, Box: target, ID: args[0], Ask: setupAsk}
		v, err := b.Load(ctx)
		if err != nil {
			return nil, err
		}
		if v.Setup != nil && !cli.CanAsk(e) && setupAsk == nil {
			return nil, flow.Usagef("abox ext setup asks its questions on a terminal. Without one, run %sext ops %s to see "+
				"the operations it runs", b.Hint(), args[0])
		}
		f := &extsetup.Flow{View: v, D: b, Out: e.Out, Err: e.Err}
		return nil, f.Run(ctx)
	})
}
