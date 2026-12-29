package cli_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// needRegistry: `pick [ID]` names the extension it was given or chose (asked counts the item source's calls), and
// `tune` asks one yes or no.
func needRegistry(asked *int, items []ui.Item) *cli.Registry {
	reg := cli.NewRegistry()
	reg.Add(
		cli.Simple(cli.Spec{Path: []string{"pick"}, Args: "[ID]", Summary: "pick an extension", NoJSON: true},
			func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
				id, err := cli.Need(ctx, e, args, 0, "extension", flow.Usagef("pick takes one extension's id"),
					func() ([]ui.Item, error) { *asked++; return items, nil })
				if err != nil {
					return nil, err
				}
				return cli.Say("picked %s", id), nil
			}),
		cli.Simple(cli.Spec{Path: []string{"tune"}, Summary: "tune it", NoJSON: true},
			func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
				on := false
				if err := cli.Form(ctx, e, "Tuning", ui.Field{Label: "On", Confirm: &on}); err != nil {
					return nil, err
				}
				return cli.Say("on %v", on), nil
			}),
	)
	return reg
}

var needItems = []ui.Item{{Name: "hindsight", Note: "memory"}, {Name: "mise", Note: "tool versions"}}

// onTerminal: the harness's standard input and standard error are a terminal's, typed the keys.
func onTerminal(h *clitest.Harness, typed string) {
	h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(typed)
}

// Given, the argument is the answer; on a terminal the choice is; Esc or Ctrl-C ends with 130 and "cancelled".
func TestNeedChoosesOnATerminal(t *testing.T) {
	asked := 0
	h := clitest.New(nil)
	if code := h.Run(needRegistry(&asked, needItems), "pick", "docker"); code != 0 || h.Out.String() != "picked docker\n" || asked != 0 {
		t.Fatalf("given: %d %q, asked %d", code, h.Out.String(), asked)
	}
	h = clitest.New(nil)
	onTerminal(h, "\x1b[B\r")
	if code := h.Run(needRegistry(&asked, needItems), "pick"); code != 0 || h.Out.String() != "picked mise\n" || asked != 1 {
		t.Fatalf("chosen: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	if h.Err.Len() == 0 {
		t.Error("nothing was drawn on standard error")
	}
	for _, typed := range []string{"\x03", "\x1b"} {
		h := clitest.New(nil)
		onTerminal(h, typed)
		code := h.Run(needRegistry(&asked, needItems), "pick")
		if code != 130 || h.Out.String() != "" || !strings.HasSuffix(h.Err.String(), "abox: cancelled\n") {
			t.Errorf("%q: %d %q %q", typed, code, h.Out.String(), h.Err.String())
		}
	}
}

// Without a terminal (or with ABOX_NON_INTERACTIVE=1) nothing is asked or drawn: the command's usage error, as it is
// without the choice (none given: one that names what is missing).
func TestNeedWithoutATerminal(t *testing.T) {
	for name, set := range map[string]func(h *clitest.Harness){
		"no terminal":      func(h *clitest.Harness) {},
		"stdin only":       func(h *clitest.Harness) { h.Env.InTTY = true },
		"stderr only":      func(h *clitest.Harness) { h.Env.ErrTTY = true },
		"non-interactive":  func(h *clitest.Harness) { onTerminal(h, "\r"); chain(h, "ABOX_NON_INTERACTIVE", "1") },
		"nothing to offer": func(h *clitest.Harness) { onTerminal(h, "\r") },
	} {
		asked := 0
		h := clitest.New(nil)
		set(h)
		items := needItems
		want := "abox: pick takes one extension's id\nusage: abox pick "
		if name == "nothing to offer" {
			items, want = nil, "abox: no extension to choose from\nusage: abox pick "
		}
		code := h.Run(needRegistry(&asked, items), "pick")
		if code != 2 || h.Out.String() != "" || !strings.HasPrefix(h.Err.String(), want) || (asked != 0) != (name == "nothing to offer") {
			t.Errorf("%s: %d %q %q, asked %d", name, code, h.Out.String(), h.Err.String(), asked)
		}
	}
	var usage *flow.UsageError
	// a command answering in JSON never asks, on a terminal too
	term := &cli.Env{InTTY: true, ErrTTY: true, In: strings.NewReader("\r"), TermErr: io.Discard, JSON: true}
	if _, err := cli.Need(context.Background(), term, nil, 0, "extension", nil, func() ([]ui.Item, error) { return needItems, nil }); !errors.As(err, &usage) {
		t.Errorf("--json asked: %v", err)
	}
	_, err := cli.Need(context.Background(), &cli.Env{}, nil, 0, "extension", nil, func() ([]ui.Item, error) { return needItems, nil })
	if !errors.As(err, &usage) || usage.Msg != "name the extension, or run this on a terminal to choose it" {
		t.Errorf("no usage error of the command's: %v", err)
	}
}

// A form's answer reaches the command; cancelled, 130; without a terminal, ui.ErrNoTerminal (the command decides).
func TestFormOnTheEnv(t *testing.T) {
	h := clitest.New(nil)
	onTerminal(h, "y")
	if code := h.Run(needRegistry(new(int), nil), "tune"); code != 0 || h.Out.String() != "on true\n" {
		t.Fatalf("y: %d %q %q", code, h.Out.String(), h.Err.String())
	}
	h = clitest.New(nil)
	onTerminal(h, "\x03")
	if code := h.Run(needRegistry(new(int), nil), "tune"); code != 130 || !strings.HasSuffix(h.Err.String(), "abox: cancelled\n") {
		t.Errorf("ctrl+c: %d %q", code, h.Err.String())
	}
	h = clitest.New(nil)
	if code := h.Run(needRegistry(new(int), nil), "tune"); code != 1 || h.Err.String() != "abox: "+ui.ErrNoTerminal.Error()+"\n" {
		t.Errorf("no terminal: %d %q", code, h.Err.String())
	}
	e := &cli.Env{}
	if _, err := cli.Select(context.Background(), e, "Which?", needItems); !errors.Is(err, ui.ErrNoTerminal) {
		t.Errorf("select, no terminal: %v", err)
	}
	var exit *flow.ExitError
	e.InTTY, e.ErrTTY, e.In, e.TermErr = true, true, strings.NewReader("\x1b"), &strings.Builder{}
	if _, err := cli.Select(context.Background(), e, "Which?", needItems); !errors.As(err, &exit) || exit.Code != 130 {
		t.Errorf("select, cancelled: %v", err)
	}
}

// chain sets one variable in the harness's environment, the others as they were.
func chain(h *clitest.Harness, key, value string) {
	getenv := h.Env.Getenv
	h.Env.Getenv = func(k string) string {
		if k == key {
			return value
		}
		return getenv(k)
	}
}
