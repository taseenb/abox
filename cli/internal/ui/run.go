package ui

import (
	"context"
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"
)

// Select and Form ask on a terminal: each runs one model as a Bubble Tea program, drawn inline at most 100 columns
// wide, until Enter ends it (Esc or Ctrl-C cancels). What they leave on the terminal is a record of the answer.

// ErrNoTerminal: Select or Form had no terminal to ask on; it drew nothing and read nothing.
var ErrNoTerminal = errors.New("no terminal to choose on")

// ErrCancelled: Esc, Ctrl-C or a stop signal left Select or Form; nothing was chosen.
var ErrCancelled = errors.New("cancelled")

// Term is the terminal Select and Form ask on: the keys come from In, the drawing goes to Out (a command's standard
// error, so its standard output stays its own). Terminal: both are a terminal's (without it they ask nothing); Getenv:
// the terminal's environment, for its colours (nil: none, as with NO_COLOR).
type Term struct {
	In       io.Reader
	Out      io.Writer
	Terminal bool
	Getenv   func(string) string
}

func (t Term) asks() bool { return t.Terminal && t.In != nil && t.Out != nil }

func (t Term) paint() Paint {
	if t.Getenv == nil {
		return Paint{Plain: true}
	}
	return PaintFor(t.Getenv, true)
}

// maxWidth: a question is drawn at most this wide, as a command's lines are.
const maxWidth = 100

// Run shows a program of a command's own (the model view) on t as Select and Form show theirs: its final model;
// ErrNoTerminal when t is not a terminal (nothing drawn, nothing read), ErrCancelled when a signal or ctx stopped it.
func Run(ctx context.Context, t Term, m tea.Model) (tea.Model, error) {
	if !t.asks() {
		return nil, ErrNoTerminal
	}
	return run(ctx, t, m)
}

// run shows m on t until it quits; ErrCancelled when a signal or ctx stopped it first.
func run(ctx context.Context, t Term, m tea.Model) (tea.Model, error) {
	opts := []tea.ProgramOption{tea.WithContext(ctx), tea.WithInput(t.In), tea.WithOutput(t.Out),
		tea.WithWindowSize(maxWidth, 24)} // a size until the terminal says its own
	if t.Getenv != nil {
		opts = append(opts, tea.WithColorProfile(ProfileOf(t.Getenv)))
	}
	final, err := tea.NewProgram(m, opts...).Run()
	if err != nil {
		if errors.Is(err, tea.ErrInterrupted) || ctx.Err() != nil {
			return nil, ErrCancelled
		}
		return nil, err
	}
	return final, nil
}
