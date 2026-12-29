package life

import (
	"cmp"
	"fmt"
	"io"
	"runtime/debug"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The one step runner. When a step fails, the Undo of it and every step before runs, newest first; an Undo reports
// whether it verified what it put back ("rolled back" or "rollback incomplete"). A Do that panics fails with the panic
// as its error, so the rollback still runs.

type Step struct {
	Title string
	// Line: the words Progress shows for the step ("" its Title); Said, when set, gives them as it ends, and warn ends
	// it with "!" instead of "✓".
	Line string
	Said func() (words string, warn bool)
	// Wait: Progress shows its spinner only, no line, unless it fails. Still: no spinner while it runs (it may ask on
	// the terminal), its line when it ends.
	Wait, Still bool
	Do          func() error
	Undo        func() bool
	NoDone      bool
}

// Steps runs steps, a titled one under its "== Title" banner and ending with "done in Ns", both on Out, or its details
// when the command shows steps (sys.DetailsOf); Progress, when set, shows each titled step as one line (✓, ! or ✗).
type Steps struct {
	Out      io.Writer
	Now      func() time.Time
	Progress StepProgress
}

// StepProgress is the part of a command's progress the runner uses (flow.Progress has it): a step's spinner and its
// line (an end with no words leaves none). One that also says lines (sayer: flow.Progress) shows a Still step without
// a spinner and a step's warning as "!"; another shows them as it shows every step.
type StepProgress interface {
	Start(words string) (end func(ok bool, words string))
}

// sayer is a progress that writes a line with nothing to wait for: ✓ (Say) or ! (Warn).
type sayer interface {
	Say(words string)
	Warn(words string)
}

type StepsResult struct {
	Err    error
	Undone bool
}

func (r Steps) Run(steps []Step) StepsResult {
	for i, s := range steps {
		var started time.Time
		shown := r.Progress != nil && s.Title != ""
		_, says := r.Progress.(sayer)
		s.Still = s.Still && says
		words := cmp.Or(s.Line, s.Title)
		end := func(bool, string) {}
		if s.Title != "" {
			started = r.Now()
			fmt.Fprintf(sys.DetailsOf(r.Out), "\n== %s\n", s.Title)
		}
		if shown && !s.Still {
			end = r.Progress.Start(words)
		}
		if err := r.do(s); err != nil {
			if shown && s.Still {
				end = r.Progress.Start(words)
			}
			end(false, words)
			undone := true
			for j := i; j >= 0; j-- {
				if steps[j].Undo != nil && !steps[j].Undo() {
					undone = false
				}
			}
			return StepsResult{Err: err, Undone: undone}
		}
		if s.Title != "" && !s.NoDone {
			fmt.Fprintf(sys.DetailsOf(r.Out), "   done in %ds\n", int(r.Now().Sub(started).Seconds()))
		}
		if shown {
			r.ended(s, words, end)
		}
	}
	return StepsResult{Undone: true}
}

// ended shows a titled step's line as it ends well: its Said words when it has them, "!" for a warning.
func (r Steps) ended(s Step, words string, end func(bool, string)) {
	warn := false
	if s.Said != nil {
		words, warn = s.Said()
	}
	say, says := r.Progress.(sayer)
	switch {
	case warn && says:
		end(true, "")
		say.Warn(words)
	case s.Wait && !warn:
		end(true, "")
	case s.Still:
		say.Say(words)
	default:
		end(true, words)
	}
}

// do runs the step's Do; a panic's stack goes to the details.
func (r Steps) do(s Step) (err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(sys.DetailsOf(r.Out), "panic: %v\n%s", p, debug.Stack())
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return s.Do()
}
