package life

import (
	"context"
	"flag"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/life"
)

type idList []string

func (l *idList) String() string      { return strings.Join(*l, ",") }
func (l *idList) Set(id string) error { *l = append(*l, id); return nil }

func backupCommand() *cli.Command {
	type request struct {
		out       string
		skip      idList
		scheduled bool
	}
	return cli.Define(cli.Spec{
		Path:    []string{"backup"},
		Summary: "back up the whole box into one archive",
		Long: "Writes abox-STAMP.tar.gz and its .sha256. The archive holds your configuration and skills, agentd's state, the sealed credentials and " +
			"each extension's data. It runs nightly. /var/backups/abox keeps only the newest archive, so keep a " +
			"copy off the box.",
		Examples: []string{
			"sudo abox backup --out /srv/backups",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemotePassthrough,
		NoJSON: true,
		// a part's hook may take minutes: from a client, its terminal draws the spinner
		Progress: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.StringVar(&r.out, "out", "", "write the archive to `DIR` (it keeps every archive)")
		fs.Var(&r.skip, "skip", "leave the extension `ID` out (repeatable)")
		// --scheduled is abox-backup.service's (the nightly timer), not typed: help leaves it out
		fs.BoolVar(&r.scheduled, "scheduled", false, cli.HiddenFlag+"the nightly timer's run: only the extensions with data.scheduled; a busy box is no error")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		admin, err := e.Admin(ctx, p)
		if err != nil {
			return nil, err
		}
		// quiet: a line per part, the hooks' and the parts' own lines the details
		q, done := e.Quiet()
		k := &life.BoxBackup{Ctx: ctx, S: q.Session, P: p, B: apply.New(ctx, q.Logged().Session, p, e.IsRoot != nil && e.IsRoot()),
			AdminHome: admin.Home, Out: r.out, Skip: r.skip, Scheduled: r.scheduled, Progress: q.Progress}
		var dest string
		err = q.Audited(ctx, "backup.create", map[string]any{"scheduled": r.scheduled}, func() (err error) {
			dest, err = k.Run()
			return err
		})
		if err = done(err); err != nil || dest == "" {
			return nil, err
		}
		size := ""
		if info, err := e.FS.Stat(dest); err == nil {
			size = " (" + life.SizeOf(info.Size()) + ")"
		}
		return cli.Say("Archive: %s%s · keep a copy off the box", dest, size), nil
	})
}
