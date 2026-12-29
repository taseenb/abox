package extcmd

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ui"
)

func restoreCommand() *cli.Command {
	type request struct {
		noBackup bool // --no-backup: for data that cannot be backed up, such as a damaged database
	}
	return cli.Define(cli.Spec{
		Path:    []string{"ext", "restore"},
		Args:    "[ID] [ARCHIVE|DIR]",
		Summary: "restore one extension's data",
		Long: "ARCHIVE comes from abox backup or abox ext backup. Without ARCHIVE or DIR, the newest one. " +
			"The data it replaces are backed up first.",
		Examples: []string{
			"sudo abox ext restore hindsight /var/backups/abox/hindsight/hindsight-20261201T020000Z.tar.gz",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.BoolVar(&r.noBackup, "no-backup", false, "do not back up the data that it replaces")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		usage := flow.Usagef("ext restore takes one extension's id and at most one archive or folder")
		if len(args) > 2 {
			return nil, usage
		}
		id, err := installedWith(ctx, e, args, usage, func(m *ext.Manifest) bool { return m.Data != nil && m.Data.Restore != "" })
		if err != nil {
			return nil, err
		}
		from := ""
		if len(args) == 2 {
			from = args[1]
		}
		q, done := e.Quiet()
		env, v, err := envView(ctx, q.Logged()) // the hook's log: the details
		if err != nil {
			return nil, done(err)
		}
		eng, err := extflow.Engine(ctx, env, v)
		if err != nil {
			return nil, done(err)
		}
		if from == "" && cli.CanAsk(e) {
			if archives := eng.ExtArchives(id); len(archives) > 1 {
				items := make([]ui.Item, 0, len(archives))
				for _, a := range archives {
					items = append(items, ui.Item{Name: filepath.Base(a), Note: filepath.Dir(a)})
				}
				i, err := cli.Select(ctx, e, "Which archive?", items)
				if err != nil {
					return nil, done(err)
				}
				from = archives[i]
			}
		}
		var res engine.Restored
		q.Step("Restoring "+id+"'s data", func() (bool, string) {
			err = q.Audited(ctx, "backup.restore", map[string]any{"ext": id}, func() (err error) {
				res, err = eng.ExtRestore(id, from, r.noBackup)
				return err
			})
			if err != nil {
				return false, id + "'s data were not restored"
			}
			return true, "Restored " + id + "'s data"
		})
		if err = done(err); err != nil {
			return nil, err
		}
		said := fmt.Sprintf("restore ok: %s from %s", id, res.From)
		if res.Before != "" {
			said += fmt.Sprintf("\nThe data from before: %s\nTo undo: sudo abox ext restore %s %s", res.Before, id, res.Before)
		}
		return cli.Say("%s", said), nil
	})
}
