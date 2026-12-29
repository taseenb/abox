package webcmd

import (
	"context"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/render"
)

type Switched struct {
	OK      bool `json:"ok"`
	Enabled bool `json:"enabled"`
}

func (s Switched) Human(w io.Writer, r *render.Renderer) {
	if s.Enabled {
		fmt.Fprintf(w, "the web UI is on. Get a login link with %s\n", r.Hint(true, "web"))
		return
	}
	fmt.Fprintf(w, "the web UI is off and stays off across upgrades. Turn it on again with %s\n", r.Hint(true, "web enable"))
}

func switchCommand(verb string) *cli.Command {
	summary := "turn the web UI on and keep it on after reboots"
	if verb == "disable" {
		summary = "turn the web UI off and keep it off after upgrades"
	}
	return cli.Simple(cli.Spec{
		Path:     []string{"web", verb},
		Summary:  summary,
		Examples: []string{"abox -b prod web " + verb},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteDecode,
		Decode:   cli.DecodeAs[Switched],
	}, func(ctx context.Context, e *cli.Env, _ []string) (cli.Result, error) {
		return boxSwitch(ctx, e, verb == "enable")
	})
}
