//go:build aboxtesthooks

package testhooks

import (
	"context"
	"fmt"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
	hooks "github.com/taseenb/abox/cli/internal/testhooks"
)

// internalDevAccount makes or adopts the person's account with the core's EnsureDev, for the privileged suite's
// person section without a box: the account ABOX_USER's name and -dev, recorded in ABOX_INSTANCE when that exists.
// Its last line: NAME UID GROUP HOME.
func internalDevAccount() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "dev-account"},
		Summary: "make or adopt the person's account (EnsureDev)",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 0 {
			return nil, flow.Usagef("usage: abox internal dev-account")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		test := hooks.Test(e.Getenv)
		st := newStep(ctx, e, p)
		acct := &life.Account{Ctx: st.ctx, S: st.s, P: p, Box: st.box, Test: test, Out: e.Out, Err: e.Err}
		dev, err := life.NewDevAccount(acct).EnsureDev(&sys.InstanceFile{FS: st.s.FS, Path: p.Instance, Owners: !test})
		if err != nil {
			return nil, st.end(err)
		}
		st.done()
		fmt.Fprintln(e.Out, dev.Name, dev.UID, dev.Group, dev.Home)
		return nil, nil
	})
}

// internalPersonSandbox prints the person's units' sandbox (session.Sandbox), one systemd property a line, as the
// sessions run them: the person's home writable, the agents' and the admin's homes hidden.
func internalPersonSandbox() *cli.Command {
	const words = "DEV_HOME AGENTS_HOME ADMIN_HOME"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "person-sandbox"},
		Args:    words,
		Summary: "the person's units' sandbox properties",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 3 {
			return nil, flow.Usagef("usage: abox internal person-sandbox " + words)
		}
		for _, prop := range session.Sandbox(box.DevAccount{Home: args[0]}, args[1], args[2], nil) {
			fmt.Fprintln(e.Out, prop)
		}
		return nil, nil
	})
}
