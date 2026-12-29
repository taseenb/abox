// Package config holds the box's config commands.
package config

import (
	"io"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
)

func Register(reg *cli.Registry, client *remote.Client) {
	reg.Add(showCommand(), validateCommand(), editCommand(), syncCommand(client), stateCommand(), writeCommand(),
		restartOwedCommand())
}

type raw []byte

func (r raw) Human(w io.Writer, _ *render.Renderer) { _, _ = w.Write(r) }

// checkFileOn checks a config file, then its extensions against this box's catalog (ABOX_SRC's tree when set).
func checkFileOn(e *cli.Env, p box.Paths, path string) (any, []string) {
	return apply.CheckConfigFileIn(e.FS, path, apply.SourceTree(e.Getenv, p), p)
}
