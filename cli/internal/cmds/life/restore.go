package life

import (
	"context"
	"flag"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/ui"
)

func restoreCommand() *cli.Command {
	type request struct {
		dry  bool
		hint string
	}
	return cli.Define(cli.Spec{
		Path:    []string{"restore"},
		Args:    "[ARCHIVE]",
		Summary: "put the whole box back from an archive",
		Long: "Leaves the box on standby, your current configuration kept in ~/.abox/backups. A credential comes back only " +
			"if it is missing and opens on this box. Without ARCHIVE, it asks, or takes the newest in /var/backups/abox.",
		Examples: []string{
			"sudo abox restore /var/backups/abox/abox-20261203T033000Z.tar.gz",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
		// from a client with no terminal of its own on the box, its terminal draws the parts' spinner
		Progress: true,
		// the client's own command, for the next steps the box prints straight to its terminal
		ClientHintFlag: "hint",
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.dry, "dry-run", false, "check the archive and show what it holds; change nothing")
		fs.StringVar(&r.hint, "hint", "", cli.HiddenFlag+"the command that reaches this box where it was typed (set by the client)")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 1 {
			return nil, flow.Usagef("restore takes at most one archive")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		admin, err := e.Admin(ctx, p)
		if err != nil {
			return nil, err
		}
		// quiet: a line per part, what each one did the details; the archive and the question stay visible
		q, done := e.Quiet()
		k := &life.BoxRestore{Ctx: ctx, S: q.Session, P: p, B: apply.New(ctx, q.Logged().Session, p, e.IsRoot != nil && e.IsRoot()),
			AdminHome: admin.Home, DryRun: r.dry, Progress: q.Progress, Hint: r.hint}
		res, err := restore(ctx, q, k, args)
		return res, done(err)
	})
}

// restore: the archive named (args), or on a terminal chosen among the box's and asked about once; without one the
// newest in /var/backups/abox, no question.
func restore(ctx context.Context, q *cli.Env, k *life.BoxRestore, args []string) (cli.Result, error) {
	asking := len(args) == 0 && cli.CanAsk(q)
	switch {
	case len(args) == 1:
		k.Archive = args[0]
	case asking:
		path, err := chooseArchive(ctx, q, k)
		if err != nil {
			return nil, err
		}
		k.Archive = path
	}
	a, err := k.Open()
	if err != nil {
		return nil, err
	}
	if k.DryRun {
		return nil, k.Run()
	}
	if asking {
		k.Tell(q.Out, a)
		k.Changes(q.Out)
		yes := false
		if err := cli.Form(ctx, q, "Restore "+filepath.Base(a.Path),
			ui.Field{Label: "Restore it? Box on standby", Confirm: &yes}); err != nil {
			return nil, err
		}
		if !yes {
			return cli.Say("not restored: nothing was changed"), nil
		}
	}
	if err := q.Audited(ctx, "backup.restore", map[string]any{"archive": a.Path}, k.Run); err != nil {
		return nil, err
	}
	return cli.Say("Restored; %s", k.Paused()), nil
}

// chooseArchive: the box's archives newest first, chosen on q's terminal when there are several ("": none, Open says
// where it looked).
func chooseArchive(ctx context.Context, q *cli.Env, k *life.BoxRestore) (string, error) {
	list := life.BoxArchives(q.Session, k.P, k.AdminHome)
	switch len(list) {
	case 0:
		return "", nil
	case 1:
		return list[0].Path, nil
	}
	items := make([]ui.Item, len(list))
	for i, a := range list {
		items[i] = ui.Item{Name: a.Path, Note: a.Note()}
	}
	at, err := cli.Select(ctx, q, "Which archive?", items)
	if err != nil {
		return "", err
	}
	return list[at].Path, nil
}
