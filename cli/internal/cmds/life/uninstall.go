package life

import (
	"context"
	"flag"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/testhooks"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/ui"
)

func uninstallCommand() *cli.Command {
	type request struct {
		opt      life.UninstallOptions
		purgeAll bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"uninstall"},
		Summary: "remove abox from the box, keeping its data unless purged",
		Long: "Shows its plan and asks first. The data, backups, logs and ~/.abox stay unless a --purge-* option " +
			"deletes them. The command prints how to delete the kept data later.",
		Examples: []string{"sudo abox uninstall --dry-run", "sudo abox uninstall --purge-all --yes",
			"sudo abox uninstall --keep-workspace /home/admin/clones"},
		Where:    cli.OnBox,
		AfterBox: true,
		Needs:    cli.NeedRoot,
		Remote:   cli.RemoteInteractive,
		NoJSON:   true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.opt.DryRun, "dry-run", false, "print the removal plan; change nothing")
		fs.BoolVar(&r.opt.Yes, "yes", false, "do not ask; confirms the clones' and --purge-data's deletions")
		fs.BoolVar(&r.opt.PurgeData, "purge-data", false, "also delete the extensions' data, images and credentials, the backups and the upgrade snapshots")
		fs.BoolVar(&r.opt.PurgeLogs, "purge-logs", false, "also delete /var/log/abox")
		fs.BoolVar(&r.opt.PurgeConfig, "purge-config", false, "also delete ~/.abox (the admin's configuration)")
		fs.BoolVar(&r.opt.PurgePackages, "purge-packages", false, "also remove the other packages abox installed")
		fs.BoolVar(&r.purgeAll, "purge-all", false, "--purge-data, --purge-logs, --purge-config and --purge-packages (--keep-account and --keep-credentials still apply)")
		fs.BoolVar(&r.opt.KeepAccount, "keep-account", false, "keep the service account, home, linger and workspace")
		fs.StringVar(&r.opt.KeepWorkspace, "keep-workspace", "", "copy the workspace clones first to `DIR`, the person's work to DIR/person (DIR must not exist yet)")
		fs.BoolVar(&r.opt.KeepCredentials, "keep-credentials", false, "keep every sealed credential, including created ones")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("uninstall does not take %s", args[0])
		}
		if r.purgeAll {
			o := &r.opt
			o.PurgeData, o.PurgeLogs, o.PurgeConfig, o.PurgePackages = true, true, true, true
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		test := testhooks.Test(e.Getenv)
		root := e.IsRoot != nil && e.IsRoot()
		// quiet: the plan and the summary shown, a line per phase, the rest the details (shown with -v or on a failure)
		q, done := e.Quiet()
		b := apply.New(ctx, q.Session, p, root)
		acct := &life.Account{Ctx: ctx, S: q.Session, P: p, Box: b, Test: test, Out: q.Out, Err: q.Err}
		u := &life.Uninstall{Ctx: ctx, S: q.Session, P: p, Box: b, Acct: acct, Test: test, Opt: r.opt, Progress: q.Progress,
			Ask: asker(ctx, q, "Uninstall abox from this box?")}
		return nil, done(u.Run())
	})
}

// asker is the one question after a plan, on e's terminal (nil without one: the command goes on as told).
func asker(ctx context.Context, e *cli.Env, question string) func() (bool, error) {
	if !cli.CanAsk(e) {
		return nil
	}
	return func() (bool, error) {
		yes := false
		if err := cli.Form(ctx, e, question, ui.Field{Label: "Go ahead", Confirm: &yes}); err != nil {
			return false, err
		}
		return yes, nil
	}
}

func purgeCommand() *cli.Command {
	type request struct{ dry, yes bool }
	return cli.Define(cli.Spec{
		Path:    []string{"purge-retained"},
		Summary: "remove what a default uninstall kept",
		Long: "Deletes what abox uninstall kept (/var/lib/abox/retained.json), then /var/lib/abox. " +
			"Works only after an uninstall, from the release tree: sudo ./uninstall.sh --purge-retained.",
		Examples: []string{"sudo ./uninstall.sh --purge-retained --dry-run"},
		Where:    cli.OnBox,
		AfterBox: true,
		Needs:    cli.NeedRoot,
		Remote:   cli.RemoteInteractive,
		NoJSON:   true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.dry, "dry-run", false, "print what would be removed; change nothing")
		fs.BoolVar(&r.yes, "yes", false, "do not ask")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if len(args) > 0 {
			return nil, flow.Usagef("purge-retained does not take %s", args[0])
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		g := &life.Purge{S: q.Session, P: p, Test: testhooks.Test(e.Getenv), Dry: r.dry, Progress: q.Progress}
		if !r.yes {
			g.Ask = asker(ctx, q, "Remove what the uninstall kept?")
		}
		return nil, done(g.Run())
	})
}
