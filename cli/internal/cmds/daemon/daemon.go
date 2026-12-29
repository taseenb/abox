// Package daemon holds `abox standby on|off|skip`: it creates and removes the STANDBY file agentd reads, shows it,
// and skips the sources' backlog.
package daemon

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

func Register(reg *cli.Registry) {
	reg.Add(standbyCommand(), auditCommand())
}

const onWords = "The box is on standby: it starts no new work, and the running tasks go on.\n"

type Switched struct {
	ops.Switched
	// Skipped: standby off --skip (or its question answered skip), the sources skipped first
	Skipped *Skipped `json:"skipped,omitempty"`
	shown   bool     // `abox standby` with no word: the state, no change
}

func (s Switched) Human(w io.Writer, r *render.Renderer) {
	if s.Skipped != nil {
		s.Skipped.Human(w, r)
	}
	switch {
	case !s.Standby && s.shown:
		fmt.Fprint(w, "The box is not on standby: it takes new work.\n")
		return
	case !s.Standby:
		fmt.Fprint(w, "The box takes new work again.\n")
		return
	}
	fmt.Fprint(w, onWords)
	if s.shown {
		fmt.Fprintf(w, "To end it, `%s`.\n", r.Hint(true, "standby off"))
		return
	}
	if s.Runs > 1 {
		fmt.Fprintf(w, "The %d tasks running keep working, and spending, with no budget check and nothing delivered until\n", s.Runs)
		fmt.Fprintf(w, "`%s`. To end one, `%s` (the tasks are in `%s`).\n", r.Hint(true, "standby off"), r.Hint(true, "stop TASK"), r.Hint(true, "tasks"))
	} else {
		fmt.Fprint(w, "A task running keeps working, and spending, with no budget check and nothing delivered until\n")
		fmt.Fprintf(w, "`%s`. To end it, `%s` (the tasks are in `%s`).\n", r.Hint(true, "standby off"), r.Hint(true, "stop TASK"), r.Hint(true, "tasks"))
	}
	fmt.Fprint(w, "agentd acts on a stop at its next tick, even on standby.\n")
}

// skipQueued: standby off's refusal when agentd queues the skip (busy beside a run's step).
const skipQueued = "agentd is busy and skips the backlog at its next tick, so standby stays on. Run " + render.BoxHint +
	"standby off --skip again in a moment."

// asksAfter: standby off asks, past this time on standby, whether to read or skip what came meanwhile.
const asksAfter = time.Hour

type standbyFlags struct{ read, skip bool }

func standbyCommand() *cli.Command {
	spec := cli.Spec{
		Path:    []string{"standby"},
		Args:    "[on|off|skip]",
		Summary: "no new work while on standby",
		Long: "on: no task starts, nothing is polled; running tasks keep spending, unchecked, delivering nothing until " +
			"off. off past an hour asks: read or skip what came meanwhile? skip: every source reads from now. No word: " +
			"the state.",
		Examples: []string{"sudo abox standby on"},
		Where:    cli.OnBox,
		Needs:    cli.NeedRoot | cli.NeedInstalled,
		Remote:   cli.RemoteInteractive,
	}
	declare := func(fs *flag.FlagSet, f *standbyFlags) {
		fs.BoolVar(&f.read, "read", false, "off's answer")
		fs.BoolVar(&f.skip, "skip", false, "off's answer")
	}
	return cli.Define(spec, declare, func(ctx context.Context, e *cli.Env, f *standbyFlags, args []string) (cli.Result, error) {
		word := ""
		if len(args) == 1 {
			word = args[0]
		}
		switch {
		case len(args) > 1 || (word != "" && word != "on" && word != "off" && word != "skip"):
			return nil, flow.Usagef("standby takes on, off or skip, or no word to show the state")
		case (f.read || f.skip) && word != "off":
			return nil, flow.Usagef("--read and --skip go with standby off")
		case f.read && f.skip:
			return nil, flow.Usagef("standby off takes --read or --skip, not both")
		}
		p, err := e.BoxPaths(ctx, false)
		if err != nil {
			return nil, err
		}
		deps := func() ops.Deps { return ops.CLIDeps(ctx, e.Session, p, e.Warnf) }
		switch word {
		case "":
			_, err := e.Session.FS.Stat(p.Paused)
			return Switched{Switched: ops.Switched{Standby: err == nil, File: p.Paused, Since: ops.StandbySince(e.Session.FS, p.Paused)}, shown: true}, nil
		case "skip":
			return skip(ctx, e, deps())
		case "off":
			read, err := readOrSkip(e, f, ops.StandbySince(e.Session.FS, p.Paused))
			if err != nil {
				return nil, err
			}
			var skipped *Skipped
			if !read {
				if skipped, err = skip(ctx, e, deps()); err != nil {
					return nil, err
				}
				// a queued skip has not dropped the cursors yet: off now would let the loop read the backlog the admin chose to
				// skip, so standby stays on until a skip answers done
				if skipped.Answer == "queued" {
					return nil, errors.New(skipQueued)
				}
			}
			res, err := ops.Do(ctx, deps(), ops.Must("standby.off"), ops.NoArgs{})
			if err != nil {
				return nil, err
			}
			return Switched{Switched: res.(ops.Switched), Skipped: skipped}, nil
		}
		res, err := ops.Do(ctx, deps(), ops.Must("standby.on"), ops.NoArgs{})
		if err != nil {
			return nil, err
		}
		return Switched{Switched: res.(ops.Switched)}, nil
	})
}

// readOrSkip: whether standby off reads what came meanwhile (true) or skips it. A flag answers; under an hour on
// standby it reads; past one it asks, and with no terminal (or --json) nothing changes.
func readOrSkip(e *cli.Env, f *standbyFlags, since string) (bool, error) {
	if f.read || f.skip {
		return f.read, nil
	}
	start, ok := render.ParseTimestamp(since)
	if !ok || e.Session.Now().Sub(start) <= asksAfter {
		return true, nil
	}
	age := ops.StandbyFor(e.Session.Now().Sub(start))
	refused := fmt.Errorf("The box was on standby for %s, and there is no terminal to ask whether to read the comments "+
		"made meanwhile or skip them, so nothing changed. Run %sstandby off --read or --skip.", age, render.BoxHint)
	if e.JSON {
		return false, refused
	}
	answer, err := e.Prompt.Ask(fmt.Sprintf("The box was on standby for %s. Read the comments made meanwhile, or skip them? [read/skip] ", age))
	switch {
	case errors.Is(err, sys.ErrNoTerminal):
		return false, refused
	case errors.Is(err, sys.ErrInterrupted):
		return false, flow.Exit(130)
	case err != nil:
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "read", "r":
		return true, nil
	case "skip", "s":
		return false, nil
	}
	return false, errors.New("the answer is read or skip, so nothing changed")
}

// Skipped: standby skip's answer, each source with the age of its last read.
type Skipped struct {
	ops.SourcesSkipped
	now time.Time
}

func skip(ctx context.Context, e *cli.Env, d ops.Deps) (*Skipped, error) {
	res, err := ops.Do(ctx, d, ops.Must("sources.skip"), ops.NoArgs{})
	if err != nil {
		return nil, err
	}
	return &Skipped{SourcesSkipped: res.(ops.SourcesSkipped), now: e.Session.Now()}, nil
}

func (s *Skipped) Human(w io.Writer, _ *render.Renderer) {
	switch {
	case s.Answer == "queued":
		fmt.Fprint(w, "agentd is busy: it skips the backlog at its next tick.\n")
		return
	case len(s.Skipped) == 0:
		fmt.Fprint(w, "No source has read anything yet: there is no backlog to skip.\n")
		return
	}
	header := "Skipped the backlog: every source reads from now.\n"
	for _, src := range s.Skipped {
		if src.From != "" {
			header = "Skipped the backlog: every source reads from now; one held back is asked later and may read from then.\n"
		}
	}
	fmt.Fprint(w, header)
	for _, src := range s.Skipped {
		line := "its last read's time is not known"
		if at, ok := render.ParseTimestamp(src.At); ok {
			line = "its last read was " + ops.StandbyFor(s.now.Sub(at)) + " ago"
		}
		// Its floor or a back-off holds its first ask; one that takes the skip's time reads from the skip, one that does not
		// reads from that ask
		if from, ok := render.ParseTimestamp(src.From); ok {
			line += "; held back, it is asked in " + render.Age(int64(from.Sub(s.now).Seconds())) + " and may read from then"
		}
		fmt.Fprintf(w, "  %s: %s\n", src.Source, line)
	}
}
