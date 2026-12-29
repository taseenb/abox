package cli

import (
	"context"
	"errors"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Asking on a terminal: Need, Select and Form ask on the terminal of the machine the command runs on, keys from its
// standard input and drawn on its standard error, when both are a terminal's, the command does not answer in JSON and
// ABOX_NON_INTERACTIVE is not 1. Where that is:
//   - a command run here, or a RemoteLocal one (its body runs on the client): this machine's terminal;
//   - a RemoteInteractive command run from a client: the box's end of `ssh -t`, which is the client's terminal (from
//     a client with no terminal, the box has none either). Its Args names the word in brackets (`[ID]`): a required
//     word is refused on the client before the box is reached;
//   - a RemoteDecode or RemotePassthrough command runs on the box with no terminal: it never asks, and Need gives the
//     usage error; such a command needs RemoteInteractive (or RemoteLocal) to ask.
// Esc or Ctrl-C ends the command with exit 130 and "cancelled".

// CanAsk: Need, Select and Form ask on e's terminal (a client that forwards a command to ask on the box's terminal, over
// ssh -t, checks it first: without one the usage error stays its own).
func CanAsk(e *Env) bool { return asks(e) }

// NoTerminalForBox: why a verb that asks on the box's terminal (RemoteInteractive, over ssh -t) gets none from this
// machine: standard input is no terminal, ABOX_NON_INTERACTIVE=1, or its answer is JSON (which needs no question; over
// a terminal its lines would end with CR LF and the box's standard error would mix into it); "" when it gets this one.
func (e *Env) NoTerminalForBox(json bool) string {
	switch {
	case !e.InTTY:
		return "there is none here"
	case e.Getenv != nil && e.Getenv("ABOX_NON_INTERACTIVE") == "1":
		return "with ABOX_NON_INTERACTIVE=1 it gets none"
	case json:
		return "with --json it gets none"
	}
	return ""
}

// asks: e can ask on its terminal.
func asks(e *Env) bool {
	return e.InTTY && e.ErrTTY && e.In != nil && e.TermErr != nil && !e.JSON &&
		(e.Getenv == nil || e.Getenv("ABOX_NON_INTERACTIVE") != "1")
}

func termOf(e *Env) ui.Term {
	return ui.Term{In: e.In, Out: e.TermErr, Terminal: asks(e), Getenv: e.Getenv}
}

// cancelled: a choice left with Esc or Ctrl-C ends the command with exit 130, "abox: cancelled".
func cancelled(err error) error {
	if errors.Is(err, ui.ErrCancelled) {
		return &flow.ExitError{Code: 130, Err: err}
	}
	return err
}

// Select asks for one of items on e's terminal (ui.Select): the chosen index; ui.ErrNoTerminal without a terminal
// (nothing drawn), exit 130 when cancelled.
func Select(ctx context.Context, e *Env, title string, items []ui.Item) (int, error) {
	i, err := ui.Select(ctx, termOf(e), title, items)
	return i, cancelled(err)
}

// SelectAnother is Select whose list ends with a's row, "(another…)" (ui.SelectAnother): the chosen index and "", or
// -1 and the text typed in that row.
func SelectAnother(ctx context.Context, e *Env, title string, items []ui.Item, a ui.Another) (int, string, error) {
	i, typed, err := ui.SelectAnother(ctx, termOf(e), title, items, a)
	return i, typed, cancelled(err)
}

// Form asks fields on e's terminal (ui.Form), each answer written to its field; ui.ErrNoTerminal without a terminal
// (nothing drawn, no answer written), exit 130 when cancelled.
func Form(ctx context.Context, e *Env, title string, fields ...ui.Field) error {
	return cancelled(ui.Form(ctx, termOf(e), title, fields))
}

// Need is args[i] when it was given; else, on e's terminal, the name of the item the user chooses among items()
// ("Which WHAT?"); else usage, the command's usage error as it is without the choice (nil: one that names WHAT).
// items is called only to ask; none to choose from is a usage error too.
func Need(ctx context.Context, e *Env, args []string, i int, what string, usage error,
	items func() ([]ui.Item, error)) (string, error) {
	if i < len(args) {
		return args[i], nil
	}
	if !asks(e) {
		if usage == nil {
			usage = flow.Usagef("name the %s, or run this on a terminal to choose it", what)
		}
		return "", usage
	}
	list, err := items()
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", flow.Usagef("no %s to choose from", what)
	}
	at, err := Select(ctx, e, "Which "+what+"?", list)
	if err != nil {
		return "", err
	}
	return list[at].Name, nil
}
