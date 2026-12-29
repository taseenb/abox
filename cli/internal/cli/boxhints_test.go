package cli_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// hinted is an answer with a box hint, coloured on a terminal.
type hinted struct {
	Then string `json:"then"`
}

func (h hinted) Human(w io.Writer, r *render.Renderer) { h.Paint(w, r, ui.Paint{Plain: true}) }

func (h hinted) Paint(w io.Writer, _ *render.Renderer, p ui.Paint) {
	fmt.Fprintln(w, p.Muted("then:")+" "+render.Line(h.Then))
}

// A command run for a client over ssh -t (--client-box=NAME, its streams a terminal: the client's, which it cannot
// rewrite) writes its hints in the client's form: its lines, its warnings, a coloured answer; never its JSON, and not
// where its streams are no terminal (the client reads those and rewrites them itself).
func TestABoxOverSSHTWritesItsHintsInTheClientsForm(t *testing.T) {
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"added"}, Summary: "a", Where: cli.OnBox, Remote: cli.RemoteInteractive},
		func(_ context.Context, e *cli.Env, _ []string) (cli.Result, error) {
			fmt.Fprintln(e.Err, "abox: warning: sudo abox doctor says more")
			return hinted{Then: "sudo abox ext status mise shows its health"}, nil
		}))
	for _, c := range []struct {
		args      string
		tty       bool
		colour    bool
		out, errs string
	}{
		{"--client-box=box-1 added", true, false, "then: abox -b box-1 ext status mise shows its health\n", "abox: warning: abox -b box-1 doctor says more\n"},
		{"--client-box=box-1 added", true, true, "then: abox -b box-1 ext status mise shows its health\n", "abox: warning: abox -b box-1 doctor says more\n"},
		{"--client-box=box-1 added --json", true, false, `{"then":"sudo abox ext status mise shows its health"}` + "\n", "abox: warning: abox -b box-1 doctor says more\n"},
		{"--client-box=box-1 added", false, false, "then: sudo abox ext status mise shows its health\n", "abox: warning: sudo abox doctor says more\n"},
		{"added", true, false, "then: sudo abox ext status mise shows its health\n", "abox: warning: sudo abox doctor says more\n"},
	} {
		vars := map[string]string{}
		if c.colour {
			vars["TERM"], vars["ABOX_COLOR"] = "xterm-256color", "1"
		}
		h := clitest.New(onABox(t, vars))
		h.Env.OutTTY, h.Env.ErrTTY = c.tty, c.tty
		code := h.Run(reg, strings.Fields(c.args)...)
		if out := ansi.Strip(h.Out.String()); code != 0 || out != c.out || h.Err.String() != c.errs {
			t.Errorf("%q (terminal %v, colour %v): exit %d, stdout %q, stderr %q", c.args, c.tty, c.colour, code, out, h.Err.String())
		}
	}
}
