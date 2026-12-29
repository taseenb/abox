package repos

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// asks is how the repos verbs ask on their terminal: one choice, its list ending with a typed row (cli.SelectAnother),
// or a form (cli.Form). A test scripts it.
type asks struct {
	choose func(ctx context.Context, title string, items []ui.Item, another ui.Another) (int, string, error)
	form   func(ctx context.Context, title string, fields ...ui.Field) error
}

// asksOf: e's terminal's questions.
var asksOf = func(e *cli.Env) asks {
	return asks{
		choose: func(ctx context.Context, title string, items []ui.Item, another ui.Another) (int, string, error) {
			return cli.SelectAnother(ctx, e, title, items, another)
		},
		form: func(ctx context.Context, title string, fields ...ui.Field) error {
			return cli.Form(ctx, e, title, fields...)
		},
	}
}

// pickRepository asks which of the repositories the box's repo host sees to add: those not on the box already, each
// with its visibility and default branch, the list filtered as the admin types; its last row takes another typed by its
// owner/name (one the list lacks: the host cut it at its first 500, or the credential does not see it yet; the box
// checks its access when it adds it).
func pickRepository(ctx context.Context, ask asks, cands *Candidates) (box.Candidate, error) {
	var offered []box.Candidate
	var items []ui.Item
	for _, c := range cands.Repos {
		if !c.Managed {
			offered = append(offered, c)
			items = append(items, ui.Item{Name: c.Slug, Note: repoflow.VisibilityWord(c.Private) + " · " + c.Base})
		}
	}
	if len(items) == 0 && !cands.Truncated {
		return box.Candidate{}, errors.New("every repository that the box's repo host credential can see is on this box already. Run abox repos list to see them")
	}
	note := "type its owner/name"
	if cands.Truncated {
		note += fmt.Sprintf(" (only the first %d are listed)", len(cands.Repos))
	}
	i, typed, err := ask.choose(ctx, "Which repository?", items, ui.Another{Note: note, Label: "owner/name", Placeholder: "acme/api",
		Check: func(s string) error {
			if !box.ValidRepoSlug(strings.TrimSpace(s)) {
				return errors.New("owner/name, as acme/api")
			}
			return nil
		}})
	if err != nil {
		return box.Candidate{}, err
	}
	if i >= 0 {
		return offered[i], nil
	}
	slug := strings.TrimSpace(typed)
	for _, c := range cands.Repos {
		if strings.EqualFold(c.Slug, slug) {
			if c.Managed {
				return box.Candidate{}, fmt.Errorf("%s is on this box already. Run abox repos list to see it", c.Slug)
			}
			return c, nil // one of the list's, typed
		}
	}
	return box.Candidate{Slug: slug}, nil
}
