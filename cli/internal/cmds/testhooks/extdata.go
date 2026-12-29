//go:build aboxtesthooks

package testhooks

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// internalExtData runs the data hooks of the extension at TREE as the engine does, with ACCOUNT as the agents', for the
// privileged test on a real systemd: a backup into an archive below DIR (its path printed, "nothing" for none), a restore
// from the folder DIR. The extension counts as the release's own (a harness when it provides the contract).
func internalExtData() *cli.Command {
	const words = "backup|restore TREE ACCOUNT DIR"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "ext-data"},
		Args:    words,
		Summary: "run an extension's data hook as the engine does",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) != 4 || (args[0] != "backup" && args[0] != "restore") {
			return nil, flow.Usagef("usage: abox internal ext-data " + words)
		}
		p, err := box.PathsFromEnv(func(string) string { return "" }, nil)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		files := sys.OSFS{NoSync: true}
		data, err := files.ReadFile(filepath.Join(args[1], ext.ManifestFile))
		if err != nil {
			return nil, notAnAnswer(err)
		}
		m, err := ext.Parse(data, args[1])
		if err != nil {
			return nil, notAnAnswer(err)
		}
		m.Dir, m.Origin = args[1], ext.OriginAbox
		if _, err := files.Stat(filepath.Join(m.Dir, "main.ts")); err == nil {
			m.Entry = "main.ts"
		}
		getenv := func(k string) string {
			if k == box.AgentUserEnv {
				return args[2]
			}
			return ""
		}
		s := sys.Session{FS: files, Runner: sys.OSRunner{}, Getenv: getenv, Out: e.Out, Err: e.Err, Now: e.Now}
		x := engine.NewExtensions(ctx, apply.New(ctx, s, p, true), nil)
		if args[0] == "restore" {
			_, err := x.RestoreData(m, args[3])
			return nil, notAnAnswer(err)
		}
		archive, err := x.ExtensionArchive(m, args[3], m.ID)
		if archive == "" {
			archive = "nothing"
		}
		if err == nil {
			fmt.Fprintln(e.Out, archive)
		}
		return nil, notAnAnswer(err)
	})
}
