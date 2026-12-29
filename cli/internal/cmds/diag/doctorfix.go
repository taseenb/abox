package diag

import (
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// repair is the doctor's --fix, quiet: a line per repair (a spinner on a terminal), its log the details (-v shows them,
// a failure prints them), its warnings on standard error; the doctor's log (nil under its --json) keeps all three. Under
// the doctor's --json its lines go to standard error: standard output is the report alone.
func repair(e *cli.Env, d *diag.Doctor, log io.Writer, json bool) error {
	if json {
		c := *e
		c.Out, c.TermOut = e.Err, nil
		e = &c
	}
	q, done := e.Quiet()
	r := diag.Repair{Steps: q.Progress, Details: sys.DetailsOf(q.Out), Warn: q.Err}
	if log != nil {
		r = diag.Repair{Steps: logged{q.Progress, log}, Details: io.MultiWriter(r.Details, log), Warn: io.MultiWriter(r.Warn, log)}
	}
	return done(d.Fix(r))
}

// logged is a progress whose lines the doctor's log keeps too, plain.
type logged struct {
	flow.Progress
	log io.Writer
}

func (l logged) Start(words string) func(bool, string) {
	end := l.Progress.Start(words)
	return func(ok bool, said string) {
		end(ok, said)
		switch {
		case said == "":
		case ok:
			l.line(ui.OK, said)
		default:
			l.line(ui.Fail, said)
		}
	}
}

func (l logged) Warn(words string) {
	l.Progress.Warn(words)
	l.line(ui.Warn, words)
}

func (l logged) line(m ui.Mark, words string) {
	fmt.Fprintf(l.log, "%s %s\n", ui.Paint{Plain: true}.Mark(m), render.Line(words))
}
