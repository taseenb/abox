package cli_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/ui"
)

// shade is a Painted result: its mark in colour, its words as the box sent them (made safe here), -v said.
type shade struct {
	Words string `json:"words"`
}

func (s shade) Human(w io.Writer, r *render.Renderer) { s.Paint(w, r, ui.Paint{Plain: true}) }

func (s shade) Paint(w io.Writer, r *render.Renderer, p ui.Paint) {
	fmt.Fprintf(w, "%s %s verbose=%v\n", p.Mark(ui.OK), render.Line(s.Words), r.Verbose)
}

func shadeRegistry(fail bool) *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(cli.Simple(cli.Spec{Path: []string{"look"}, Summary: "look", Where: cli.OnBox, Remote: cli.RemoteDecode,
		Decode: cli.DecodeAs[shade], NamesTheBox: true},
		func(context.Context, *cli.Env, []string) (cli.Result, error) {
			if fail {
				return nil, flow.Exit(3)
			}
			return shade{Words: "ok \x1b[2Jthere"}, nil
		}))
	return reg
}

// A Painted result is coloured on a terminal with colour on, written straight to it, its words made safe by the result;
// elsewhere (a pipe, NO_COLOR) it is plain, through the safe writer. -v reaches it as Renderer.Verbose.
func TestAPaintedResultIsColouredOnATerminalOnly(t *testing.T) {
	for _, c := range []struct {
		name   string
		tty    bool
		vars   map[string]string
		colour bool
	}{
		{"a pipe", false, map[string]string{"TERM": "xterm-256color"}, false},
		{"a terminal", true, map[string]string{"TERM": "xterm-256color"}, true},
		{"NO_COLOR", true, map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, false},
	} {
		h, _ := boxHarness(onABox(t, c.vars))
		h.Env.OutTTY = c.tty
		if code := h.Run(shadeRegistry(false), "look", "-v"); code != 0 {
			t.Fatalf("%s: exit %d %q", c.name, code, h.Err.String())
		}
		out := h.Out.String()
		if strings.Contains(out, "\x1b") != c.colour || !strings.Contains(out, "ok ?[2Jthere verbose=true\n") {
			t.Errorf("%s: %q", c.name, out)
		}
	}
}

// The answer names the box: the note naming a default box is said only when the command fails.
func TestACommandThatNamesTheBoxSaysTheNoteOnlyOnFailure(t *testing.T) {
	inDir(t, "")
	for _, fail := range []bool{false, true} {
		h, _ := boxHarness(nil)
		h.Env.DefaultBox = func() (string, error) { return "home", nil }
		h.Env.Remote = func(_ context.Context, e *cli.Env, box string, c *cli.Command, _ []string) (cli.Result, error) {
			if e.BoxChosen != "the default box" || box != "home" {
				t.Errorf("chosen %q, box %q", e.BoxChosen, box)
			}
			if fail {
				return nil, flow.Exit(3)
			}
			return c.Decode([]byte(`{"words":"answer"}`))
		}
		code := h.Run(shadeRegistry(fail), "look")
		if note := strings.Contains(h.Err.String(), "abox: box home (default)\n"); note != fail || (code != 0) != fail {
			t.Errorf("fail %v: exit %d, stderr %q", fail, code, h.Err.String())
		}
	}
}
