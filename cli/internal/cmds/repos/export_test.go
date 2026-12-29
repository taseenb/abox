package repos

import (
	"context"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ui"
)

// ScriptAsks answers the repos verbs' questions with choose and form for the test's life (a terminal is still
// needed: cli.CanAsk decides whether they ask).
func ScriptAsks(t testing.TB, choose func(title string, items []ui.Item, another ui.Another) (int, string, error),
	form func(title string, fields []ui.Field) error) {
	was := asksOf
	asksOf = func(*cli.Env) asks {
		return asks{
			choose: func(_ context.Context, title string, items []ui.Item, another ui.Another) (int, string, error) {
				return choose(title, items, another)
			},
			form: func(_ context.Context, title string, fields ...ui.Field) error { return form(title, fields) },
		}
	}
	t.Cleanup(func() { asksOf = was })
}

// PickRepository is the wizard's choice of a repository, asked on e's terminal.
func PickRepository(ctx context.Context, e *cli.Env, cands *Candidates) (box.Candidate, error) {
	return pickRepository(ctx, asksOf(e), cands)
}

// Configured: the repositories set and remove offer.
func Configured(ctx context.Context, e *cli.Env) ([]ui.Item, error) { return configured(ctx, e)() }
