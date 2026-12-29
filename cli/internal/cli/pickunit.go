package cli

import (
	"context"
	"errors"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/ui"
)

// notesAtOnce: how many rows' notes are read at the same time.
const notesAtOnce = 4

// PickUnit asks which project or lone repository on e's terminal (box.Config.UnitRows), title its question and verb
// the command the person ran: a project's row is found by its members' names too. The list shows at once; each row's
// note (note nil: none) is read after it, at most notesAtOnce at a time. Without a terminal it refuses, naming the
// units (box.NeedsAUnit).
func PickUnit(ctx context.Context, e *Env, cfg *box.Config, title, verb string, note func(context.Context, box.SessionUnit) string) (string, error) {
	units := cfg.UnitRows()
	if len(units) == 0 {
		return "", errors.New("the box has no repository and no project to open. Run " + render.BoxHint + "repos add to add one")
	}
	i, err := Select(ctx, e, title, UnitItems(units, note))
	if errors.Is(err, ui.ErrNoTerminal) || errors.Is(err, sys.ErrNoTerminal) {
		return "", flow.Usagef("%s", box.NeedsAUnit(verb, box.UnitNames(units)))
	}
	if err != nil {
		return "", err
	}
	return units[i].Name, nil
}

// UnitItems: each unit's row, a project's members its other names, its note read later (note nil: none), at most
// notesAtOnce at a time. A note waiting for its slot when the choice is made (its context ended) is never read.
func UnitItems(units []box.SessionUnit, note func(context.Context, box.SessionUnit) string) []ui.Item {
	items := make([]ui.Item, len(units))
	slots := make(chan struct{}, notesAtOnce)
	for i, u := range units {
		items[i].Name = u.Name
		if u.Project {
			for _, m := range u.Members {
				items[i].Also = append(items[i].Also, m.Repo.Slug)
			}
		}
		if note != nil {
			items[i].Note = "reading…"
			items[i].Later = func(ctx context.Context) string {
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return ""
				}
				defer func() { <-slots }()
				if ctx.Err() != nil {
					return ""
				}
				return note(ctx, u)
			}
		}
	}
	return items
}
