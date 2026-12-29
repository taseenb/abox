package cli

import "github.com/taseenb/abox/cli/internal/ui"

// AskTerm is e's terminal as Need, Select and Form ask on it: a program of a command's own (the model view) runs there
// through ui.Run, so it draws only where they would, and is left the way they are (Cancelled).
func (e *Env) AskTerm() ui.Term { return termOf(e) }

// Cancelled is err with a choice left with Esc or Ctrl-C (ui.ErrCancelled) as Select and Form end the command: exit
// 130, "abox: cancelled"; any other error as it is.
func Cancelled(err error) error { return cancelled(err) }
