package extcmd

import (
	"context"
	"errors"
	"flag"
	"slices"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/opverb"
	"github.com/taseenb/abox/cli/internal/remote"
)

// `ext dev DIR`: one round of an author's loop on a box. The folder is checked here, the box's record says add or
// update, the consent is ext add's or ext update's one question, and on yes (or an unchanged tree) the extension's
// journal follows until Ctrl-C. It skips no consent: it has no --yes, --digest or --allow-root-equivalent.

type devRequest struct{ set []string }

func devCommand(client *remote.Client) *cli.Command {
	return cli.Define(cli.Spec{
		Path:     []string{"ext", "dev"},
		Args:     "DIR",
		Summary:  "add or update an extension from DIR, then follow its journal",
		Long:     "Asks once, as ext add and ext update ask.",
		Examples: []string{"abox -b box-1 ext dev hello"},
		Where:    cli.OnBox,
		Remote:   cli.RemoteLocal,
		BoxForm:  true,
		NoJSON:   true, // it asks
	}, func(fs *flag.FlagSet, r *devRequest) {
		fs.Func("set", "an option, `KEY=VALUE` (repeatable)", func(s string) error {
			r.set = append(r.set, s)
			return nil
		})
	}, func(ctx context.Context, e *cli.Env, r *devRequest, args []string) (cli.Result, error) {
		if len(args) != 1 {
			return nil, flow.Usagef("ext dev takes one extension's folder")
		}
		if !cli.CanAsk(e) {
			return nil, flow.Usagef("ext dev asks its question on a terminal, and there is none here. For a script, run abox ext add --from DIR " +
				"or abox ext update ID --from DIR, with --yes --digest DIGEST")
		}
		if e.BoxName == "" {
			if err := e.Require(cli.NeedRoot, "ext dev"); err != nil {
				return nil, err
			}
		} else if client == nil {
			return nil, errors.New("this build cannot reach boxes")
		}
		dir := args[0]
		m, err := runnable(ctx, e, dir, "dev")
		if err != nil {
			return nil, err
		}
		if e.BoxName != "" {
			return nil, clientDev(ctx, e, client, r, dir, m.ID)
		}
		return nil, boxDev(ctx, e, r, dir, m.ID)
	})
}

// clientDev: the box's record read as the person, then the tree staged, the consent drawn here and, on yes, installed.
func clientDev(ctx context.Context, e *cli.Env, client *remote.Client, r *devRequest, dir, id string) error {
	b, err := client.Box(e.BoxName)
	if err != nil {
		return err
	}
	installed, err := boxInstalled(ctx, e, client, b, id)
	if err != nil {
		return err
	}
	forID, verb := "", "add"
	if installed {
		forID, verb = id, "update"
	}
	q, done := e.Quiet()
	c, err := clientStage(ctx, q, client, b, dir, "", r.set, forID)
	if c == nil {
		return done(err)
	}
	applied := false
	install := clientInstall(ctx, client, b, verb, c, r.set)
	once := func(e *cli.Env) (*Changed, error) {
		ch, err := install(e)
		applied = err == nil
		return ch, err
	}
	if installed {
		_, err = consentAndUpdate(q, &updateRequest{set: r.set}, c, once)
		applied = applied || err == nil && c.OK && c.Unchanged
	} else {
		_, err = consentAndAdd(q, &addRequest{set: r.set}, c, once)
	}
	if err = done(err); err != nil || !applied {
		return err
	}
	_, err = client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"journal"}, Args: followArgs(id),
		Mode: remote.ModeInteractive, Root: true})
	return flow.WithExitCode(err)
}

// boxInstalled: the box's `ext list --json`, as the person (the record is theirs to read).
func boxInstalled(ctx context.Context, e *cli.Env, client *remote.Client, b remote.Box, id string) (bool, error) {
	l, err := opverb.BoxAnswer[extflow.List](ctx, e, client, remote.Request{From: e, Box: b, Verb: []string{"ext", "list"}})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(l.Extensions, func(x extflow.Entry) bool { return x.ID == id && x.Installed != "" }), nil
}

// boxDev: on the box itself, as root: ext add --from or ext update --from, then the journal in this process's place.
func boxDev(ctx context.Context, e *cli.Env, r *devRequest, dir, id string) error {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return err
	}
	q, done := e.Quiet()
	var res cli.Result
	if slices.Contains(ops.InstalledIDs(e.FS, p), id) {
		res, err = boxUpdate(ctx, q, &updateRequest{set: r.set, from: dir}, id)
	} else {
		res, err = boxAddFrom(ctx, q, &addRequest{set: r.set, from: dir})
	}
	if err = done(err); err != nil || res == nil { // declined: nothing changed
		return err
	}
	res.Human(e.Out, e.Render)
	self := "abox"
	if e.Executable != nil {
		if path, err := e.Executable(); err == nil {
			self = path
		}
	}
	return e.Replace(self, append([]string{"journal"}, followArgs(id)...))
}

func followArgs(id string) []string { return []string{"--ext", id, "-f"} }
