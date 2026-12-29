package client

import (
	"context"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
)

// RegisterDisconnect adds `abox -b BOX disconnect`: it ends a stale shared ssh connection.
func RegisterDisconnect(reg *cli.Registry, client *remote.Client) {
	reg.Add(cli.Simple(cli.Spec{
		Path:    []string{"disconnect"},
		Summary: "close the shared ssh connection to the box",
		Long: "Commands to a box share one ssh connection, which stays open a minute after the last one. The web " +
			"tunnel stays open. ABOX_SSH_MUX=0 turns the sharing off.",
		Where:  cli.OnBox,
		Remote: cli.RemoteLocal,
		NoJSON: true,
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		box, err := client.Box(e.BoxName)
		if err != nil {
			return nil, err
		}
		closed, err := remote.Disconnect(ctx, e.Session, box)
		if err != nil {
			return nil, err
		}
		if !closed {
			return cli.Say("no connection is open to %s", box.Name), nil
		}
		return cli.Say("the shared connection to %s is closed", box.Name), nil
	}))
}
