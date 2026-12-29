package extcmd

import (
	"context"
	"flag"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
)

func backupCommand() *cli.Command {
	type request struct{ out string }
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "backup"},
		Args:    "[ID]",
		Summary: "back up one extension's data",
		Long:    "It stays in /var/backups/abox/ID until abox ext purge.",
		Examples: []string{
			"sudo abox ext backup hindsight --out /srv/backups",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.StringVar(&r.out, "out", "", "write the archive to `DIR`")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		usage := flow.Usagef("ext backup takes one extension's id")
		if len(args) > 1 {
			return nil, usage
		}
		id, err := installedWith(ctx, e, args, usage, func(m *ext.Manifest) bool { return m.Data != nil && m.Data.Backup != "" })
		if err != nil {
			return nil, err
		}
		q, done := e.Quiet()
		dest, err := backupOne(ctx, q, id, r.out)
		if err = done(err); err != nil {
			return nil, err
		}
		if dest == "" {
			return nil, nil
		}
		return cli.Say("backup ok: %s", dest), nil
	})
}

// backupOne writes id's archive as one step, the hook's log the details: the archive, "" when there was nothing.
func backupOne(ctx context.Context, e *cli.Env, id, out string) (string, error) {
	env, v, err := envView(ctx, e.Logged())
	if err != nil {
		return "", err
	}
	eng, err := extflow.Engine(ctx, env, v)
	if err != nil {
		return "", err
	}
	var dest string
	e.Step("Backing up "+id+"'s data", func() (bool, string) {
		err = e.Audited(ctx, "backup.create", map[string]any{"ext": id}, func() (err error) {
			dest, err = eng.ExtBackup(id, out)
			return err
		})
		switch {
		case err != nil:
			return false, id + "'s data were not backed up"
		case dest == "":
			return true, id + " had nothing to back up"
		}
		return true, "Backed up " + id + "'s data"
	})
	return dest, err
}
