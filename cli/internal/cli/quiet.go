package cli

import (
	"io"
	"slices"

	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// Quiet turns a command to the short output and returns the Env its work runs with. There every info helper's long
// line (apply.Box.Info and the like: sys.DetailsOf its Out) goes to the details, shown as they come with -v, else held
// and printed under "Details:" when the command fails; what the work writes to Out stays visible (on standard error
// under --json); each flow.Env.Step is one line (✓ ! ✗, a spinner on a terminal); warnings stay on standard error. A
// box the work sends a request prints its finished steps as lines while the command's spinner runs (ToBox). done
// closes the steps and returns err; when the command did not fail but a step did, it prints the details first.
//
//	q, done := e.Quiet()
//	res, err := work(ctx, q) // or &q.Env for a flow
//	return res, done(err)
func (e *Env) Quiet() (q *Env, done func(err error) error) {
	steps := e.Steps()
	out, details := e.Out, e.Details()
	if e.JSON {
		out = e.Err
	}
	if e.Verbose {
		details = steps.Writer(details)
	}
	c := *e
	c.Out, c.Err = sys.Detailed(steps.Writer(out), details), steps.Writer(e.Err)
	c.Progress, c.quiet = Progress(steps), true
	if c.Prompt != nil {
		c.Prompt = sys.Held(c.Prompt, steps.Hold)
	}
	return &c, func(err error) error {
		steps.Close()
		if err == nil && steps.Failed() {
			e.ShowDetails()
		}
		return err
	}
}

// Shown is e with what Quiet holds back shown too: a plan or a diff the user reads before answering a question, or a
// dry run's, which quiet means not to hide.
func (e *Env) Shown() *Env {
	c := *e
	c.Out = shown{e.Out}
	return &c
}

// shown hides a Detailed writer's details (sys.DetailsOf of it is itself).
type shown struct{ io.Writer }

// Logged is e with all it writes to standard output in its details: an apply's whole log (the commands it runs print
// there too), shown with -v or on a failure.
func (e *Env) Logged() *Env {
	c := *e
	c.Out = sys.DetailsOf(e.Out)
	return &c
}

// ToBox is what this machine sends with a verb it runs on a box, the relay's and every request a command builds itself
// (remote.Origin): the options before the verb's words (Globals: -v; --client-term when the verb shows its steps
// (Spec.Progress), this machine's standard error is a terminal, the answer is not --json, the box has no terminal of
// its own (tty: ssh -t) and the command is not quiet (Quiet: its own spinner runs, the box's finished steps print as
// lines); --client-box=BOX when the verb shows its box (Spec.ShowsBox) or runs over ssh -t (the box writes its hints in
// this machine's form there: they reach this terminal straight, Env.boxHints), and s with the box's relayed steps drawn
// on this terminal (ui.Decode). done ends them.
func (e *Env) ToBox(s sys.Session, verb []string, box string, tty bool) (global []string, shown sys.Session, done func()) {
	c := e.command(verb)
	term := c != nil && c.Progress && e.ErrTTY && !e.JSON && e.TermErr != nil && !tty && !e.quiet
	name := ""
	if c != nil && (c.ShowsBox || tty && c.Where != OnClient) { // not the installer's, a program with its own options
		name = box
	}
	global = e.Globals(term, name)
	if !term {
		return global, s, func() {}
	}
	steps := ui.NewSteps(ui.StepsOptions{Term: e.TermErr, TermPaint: ui.PaintFor(e.Getenv, true), Width: e.Width,
		Now: e.Now, Tick: ui.NewTicker})
	s.Err, s.Out = ui.Decode(s.Err, steps), steps.Writer(s.Out)
	return global, s, steps.Close
}

// command is the registry's command at exactly path words, nil when none.
func (e *Env) command(words []string) *Command {
	if e.Registry == nil {
		return nil
	}
	for _, c := range e.Registry.All() {
		if slices.Equal(c.Path, words) {
			return c
		}
	}
	return nil
}

// BoxArgs is args as the relay sends them to the box: without the -v and --verbose the command's parsing takes as the
// global option, which ToBox sends once, before the verb. A forwarded verb's words (RawArgs) stay as they are.
func (c *Command) BoxArgs(args []string) []string {
	if c.RawArgs {
		return args
	}
	out := make([]string, 0, len(args))
	for _, w := range flow.Words(c.bind().flags, args) {
		if !w.Verbose() {
			out = append(out, w.Args...)
		}
	}
	return out
}

// NeedsTerminal: whether TerminalOnly holds for args (TerminalOnlyWords given args' words, BoxArgs' flag reading).
func (c *Command) NeedsTerminal(args []string) bool {
	if c.TerminalOnly == "" {
		return false
	}
	if c.TerminalOnlyWords == nil || c.RawArgs {
		return true
	}
	var words []string
	for _, w := range flow.Words(c.bind().flags, args) {
		if w.Position {
			words = append(words, w.Args[0])
		}
	}
	return c.TerminalOnlyWords(words)
}
