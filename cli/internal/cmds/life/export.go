// Package life holds the box's lifecycle commands: backup, restore, export, uninstall and purge-retained.
package life

import (
	"context"
	"errors"
	"flag"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/life"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Commands() []*cli.Command {
	return []*cli.Command{backupCommand(), restoreCommand(), exportCommand(), uninstallCommand(), purgeCommand()}
}

func exportCommand() *cli.Command {
	type request struct{ dir string }
	return cli.Define(cli.Spec{
		Path:    []string{"export"},
		Summary: "export the configuration without its secrets",
		Long: "Writes abox-export.json (mode 0600) into a folder on the box: your config.json and the instance manifest, " +
			"with the secrets' names but never their values.",
		Examples: []string{
			"sudo abox export --dir /root/abox-export",
		},
		Where:  cli.OnBox,
		Needs:  cli.NeedRoot,
		Remote: cli.RemoteInteractive,
		NoJSON: true,
	}, func(fs *flag.FlagSet, r *request) {
		fs.StringVar(&r.dir, "dir", "", "write abox-export.json into `DIR`")
	}, func(ctx context.Context, e *cli.Env, r *request, args []string) (cli.Result, error) {
		if r.dir == "" && !cli.CanAsk(e) {
			return nil, flow.Usagef("export needs --dir DIR")
		}
		p, err := e.BoxPaths(ctx, true)
		if err != nil {
			return nil, err
		}
		e.WarnNoModel(p)
		admin, err := e.Admin(ctx, p)
		if err != nil {
			return nil, err
		}
		dir := r.dir
		if dir == "" {
			if dir, err = askExportDir(ctx, e, engine.FinalBackups(p)); err != nil {
				return nil, err
			}
		}
		q, done := e.Quiet()
		var out string
		q.Step("Exporting the configuration and the manifest", func() (bool, string) {
			out, err = life.Export(q.Session, p, admin.File, dir, func(path string) (any, []string) {
				return apply.CheckConfigFile(e.FS, path)
			})
			if err != nil {
				return false, "not exported"
			}
			return true, "config.json checked, the manifest's secrets left out"
		})
		if err = done(err); err != nil {
			return nil, err
		}
		return cli.Say("Exported to %s", out), nil
	})
}

// askExportDir: the folder typed on e's terminal, def when none is (the box's backups folder: made 0700 as it is).
func askExportDir(ctx context.Context, e *cli.Env, def string) (string, error) {
	dir := ""
	err := cli.Form(ctx, e, "Export the configuration", ui.Field{Label: "Folder on the box", TextInput: &dir, Placeholder: def,
		Check: func(s string) error {
			if s != "" && !filepath.IsAbs(s) {
				return errors.New("enter a folder's absolute path, such as /root/abox-export, or nothing for " + def)
			}
			return nil
		}})
	if err != nil {
		return "", err
	}
	if dir == "" {
		dir = def
	}
	return dir, nil
}
