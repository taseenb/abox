// Package meta holds the commands about the CLI itself; run on a box they tell a client what that box can do.
package meta

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

func Register(reg *cli.Registry) {
	reg.Add(versionCommand(), commandsCommand())
}

type VersionInfo struct {
	Version        string `json:"version"`
	API            int    `json:"api"`
	ConfigSchema   int    `json:"config_schema"`
	InstanceSchema int    `json:"instance_schema"`
}

// Human: the one line. The version may be a box's words, and Paint's fallback writes this line to a writer that
// filters nothing (ABOX_COLOR in a pipe): written through render.Line here too.
func (v VersionInfo) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprintf(w, "abox %s\n", render.Line(v.Version))
}

// Paint: on a terminal with colour, the badge's three rows with the line beside the middle one; anywhere else (a pipe,
// a file, NO_COLOR, ABOX_COLOR in a pipe) the line alone, as a script reads it. The version may be a box's words:
// written through render.Line, as this output reaches the terminal unfiltered.
func (v VersionInfo) Paint(w io.Writer, r *render.Renderer, p ui.Paint) {
	badge, ok := p.BadgeRows()
	if r == nil || !r.Terminal || p.Plain || !ok {
		v.Human(w, r)
		return
	}
	for i, row := range badge {
		if i == len(badge)/2 {
			row += "  " + p.Bold("abox") + " " + render.Line(v.Version)
		}
		fmt.Fprintln(w, row)
	}
}

func versionCommand() *cli.Command {
	return cli.Simple(cli.Spec{
		Path:    []string{"version"},
		Summary: "print the version",
		Examples: []string{
			"abox -b prod version --json",
		},
		Where:  cli.Anywhere,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[VersionInfo],
	}, func(context.Context, *cli.Env, []string) (cli.Result, error) {
		return VersionInfo{
			Version:        buildinfo.Version,
			API:            cli.APIVersion,
			ConfigSchema:   box.ConfigSchemaVersion,
			InstanceSchema: box.InstanceSchemaVersion,
		}, nil
	})
}

type CommandList struct {
	Commands []cli.CommandInfo `json:"commands"`
}

func (l CommandList) Human(w io.Writer, _ *render.Renderer) {
	tbl := render.Table{}
	tbl.Row("COMMAND", "WHERE", "SUMMARY")
	for _, c := range l.Commands {
		tbl.Row(strings.TrimSpace(c.Command+" "+c.Args), c.Where, c.Summary)
	}
	_ = tbl.Write(w)
}

type commandsRequest struct{ all bool }

func commandsCommand() *cli.Command {
	return cli.Define(cli.Spec{
		Path:    []string{"commands"},
		Summary: "list every command with where it runs and its options",
		Long: "WHERE says which machine a command acts on:\n" +
			// a row's text too long for the width is wrapped under its column (help's longLines), so it is one line here
			"  box       the chosen box over SSH, or this machine when it is a box and none is chosen\n" +
			"  client    this machine only\n" +
			"  both      this machine, then the chosen box if any\n" +
			"  anywhere  this machine, or the box when one is chosen",
		Examples: []string{
			"abox -b prod commands --all",
		},
		Where:  cli.Anywhere,
		Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[CommandList],
	}, func(fs *flag.FlagSet, r *commandsRequest) {
		fs.BoolVar(&r.all, "all", false, "include the hidden commands")
	}, func(_ context.Context, e *cli.Env, r *commandsRequest, _ []string) (cli.Result, error) {
		return CommandList{Commands: e.Registry.Describe(r.all)}, nil
	})
}
