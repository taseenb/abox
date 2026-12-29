package ops

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/journal"
	"github.com/taseenb/abox/cli/internal/mask"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The journal and the doctor for the web: reads as root, since the web's account can read neither. The journal leaves
// the helper masked by pattern.

func init() {
	register(
		&Op{Name: "journal.read", Root: true, Timeout: 30 * time.Second, AnswerMax: journalAnswerMax, Decode: strict[JournalReadArgs],
			Run: typed(journalRead)},
		&Op{Name: "journal.follow", Root: true, Timeout: StreamTimeout, Decode: strict[JournalFollowArgs], Stream: streamed(journalFollow)},
		// about 7 s on a mini PC, 25 times that for a box with many repositories to probe
		&Op{Name: "doctor.report", Root: true, Timeout: 3 * time.Minute, Decode: strict[NoArgs], Run: typed(doctorReport)},
	)
}

func streamed[A any](run func(context.Context, Deps, A, func(any) error) error) func(context.Context, Deps, any, func(any) error) error {
	return func(ctx context.Context, d Deps, args any, emit func(any) error) error {
		a, ok := args.(A)
		if !ok {
			return BadRequest("arguments of the wrong kind (%T)", args)
		}
		return run(ctx, d, a, emit)
	}
}

// journalAnswerMax: 500 entries, JSON-escaped: about 4.6 MB.
const journalAnswerMax = 8 << 20

// JournalReadArgs: no units means the first three of journal.Default; lines are 1 to 500 (none: 100).
type JournalReadArgs struct {
	Units []string `json:"units"`
	Lines int      `json:"lines"`
}

type JournalRead struct {
	Entries []journal.Entry `json:"entries"`
	Cursor  string          `json:"cursor"`
}

type JournalFollowArgs struct {
	Units []string `json:"units"`
	After string   `json:"after"`
}

// JournalHarnesses: the box's harnesses for the journal, the default's first (apply.HarnessesAt), each with its unit
// and its words (id, alias, service); one with no unit is left out.
func JournalHarnesses(files sys.FS, p box.Paths) []journal.HarnessUnit {
	in, _ := box.LoadInstance(files, p.Instance)
	var out []journal.HarnessUnit
	for _, id := range apply.HarnessesAt(files, p) {
		h := journal.HarnessUnit{ID: id, Unit: ext.ActiveHarnessUnit(in, id), Words: []string{id}}
		if h.Unit == "" {
			continue
		}
		if prof := apply.HarnessManifest(files, p, id).HarnessProfile(); prof != nil {
			for _, w := range []string{prof.Alias, prof.Service} {
				if w != "" && !slices.Contains(h.Words, w) {
					h.Words = append(h.Words, w)
				}
			}
		}
		out = append(out, h)
	}
	return out
}

func journalUnits(d Deps, units []string) ([]string, []journal.HarnessUnit, error) {
	harnesses := JournalHarnesses(d.S.FS, d.P)
	if len(units) == 0 {
		return nil, harnesses, nil
	}
	picked, err := journal.ParseUnits(strings.Join(units, ","), harnesses)
	if err != nil {
		return nil, nil, BadRequest("each unit must be harness, an installed harness's id, agentd, web, secrets-proxy, helper, gateway or session")
	}
	return picked, harnesses, nil
}

func journalRead(ctx context.Context, d Deps, a JournalReadArgs) (JournalRead, error) {
	units, harnesses, err := journalUnits(d, a.Units)
	if err != nil {
		return JournalRead{}, err
	}
	lines := a.Lines
	if lines == 0 {
		lines = 100
	}
	if lines < 1 || lines > 500 {
		return JournalRead{}, BadRequest("lines must be 1 to 500")
	}
	entries, err := journal.Read(ctx, d.S.Runner, journal.Query{Units: units, Harnesses: harnesses, Lines: lines, Mask: mask.Text})
	if err != nil {
		return JournalRead{}, err
	}
	out := JournalRead{Entries: entries}
	if out.Entries == nil {
		out.Entries = []journal.Entry{}
	}
	for i := len(entries) - 1; i >= 0 && out.Cursor == ""; i-- {
		out.Cursor = entries[i].Cursor
	}
	return out, nil
}

func journalFollow(ctx context.Context, d Deps, a JournalFollowArgs, emit func(any) error) error {
	units, harnesses, err := journalUnits(d, a.Units)
	if err != nil {
		return err
	}
	err = journal.Follow(ctx, d.S.Runner, journal.Query{Units: units, Harnesses: harnesses, After: a.After, Mask: mask.Text},
		func(ev journal.Event) error { return emit(ev) })
	if errors.Is(err, journal.ErrBadCursor) {
		return &Error{Kind: KindBadCursor, Detail: "the journal cannot start after that cursor. Read its last lines again", Err: err}
	}
	return err
}

// doctorReport has no repair (--fix stays the CLI's). Not audited: it writes only what every doctor run records.
func doctorReport(ctx context.Context, d Deps, _ NoArgs) (diag.DoctorReport, error) {
	e := d.env()
	opt := diag.DoctorOptions{JSON: true, ProbeProgram: e.ProbeProgram(d.P), CommandCheck: engine.CommandCheckOf}
	if admin, err := e.Admin(ctx, d.P); err == nil {
		opt.AdminUser, opt.AdminHome = admin.User, admin.Home
	}
	s := e.Session
	s.Out = e.Err // as `abox doctor --json`: what the checks would say goes where the report does not
	root := e.IsRoot == nil || e.IsRoot()
	return diag.NewDoctor(ctx, s, d.P, root, opt).Run().Report(), nil
}
