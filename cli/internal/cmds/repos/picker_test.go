package repos_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/ui"
)

func someCandidates() *repos.Candidates {
	var cands []box.Candidate
	for i := 0; i < 25; i++ {
		cands = append(cands, box.Candidate{Slug: fmt.Sprintf("acme/svc-%02d", i), Base: "main"})
	}
	return &repos.Candidates{Repos: append(cands, box.Candidate{Slug: "acme/web", Base: "trunk", Private: true},
		box.Candidate{Slug: "acme/site", Base: "main", Managed: true})}
}

// asked is one question a test answers: its title, and the item chosen (a choice; typed: the text typed in its last
// row) or the answers by label (a form: a string for a text or a radio, a bool for a yes or no).
type asked struct {
	title  string
	pick   string
	typed  string
	answer map[string]any
}

// scriptAsks answers the repos verbs' questions in order; a question not in the script, or asked under another title,
// fails the test, and so does one left unasked. It returns what was asked: each choice's items, each form's fields.
func scriptAsks(t *testing.T, script ...asked) *questions {
	t.Helper()
	q := &questions{offered: map[string][]ui.Item{}, another: map[string]ui.Another{}, fields: map[string][]ui.Field{}}
	offered := q.offered
	next := func(title string) (asked, error) {
		if len(script) == 0 {
			t.Errorf("asked %q, not in the script", title)
			return asked{}, ui.ErrCancelled
		}
		a := script[0]
		script = script[1:]
		if a.title != title {
			t.Errorf("asked %q, the script has %q", title, a.title)
		}
		return a, nil
	}
	repos.ScriptAsks(t, func(title string, items []ui.Item, another ui.Another) (int, string, error) {
		offered[title], q.another[title] = items, another
		a, err := next(title)
		if err != nil {
			return -1, "", err
		}
		if a.typed != "" {
			if err := another.Check(a.typed); err != nil {
				t.Errorf("%q: the typed row refused %q: %v", title, a.typed, err)
			}
			return -1, a.typed, nil
		}
		for i, it := range items {
			if it.Name == a.pick {
				return i, "", nil
			}
		}
		t.Errorf("%q offers no %q: %+v", title, a.pick, items)
		return -1, "", ui.ErrCancelled
	}, func(title string, fields []ui.Field) error {
		q.fields[title] = fields
		a, err := next(title)
		if err != nil {
			return err
		}
		for label, v := range a.answer {
			i := slicesIndex(fields, label)
			if i < 0 {
				t.Errorf("%q has no field %q", title, label)
				continue
			}
			f := fields[i]
			switch x := v.(type) {
			case bool:
				*f.Confirm = x
			case string:
				if f.Radio != nil {
					*f.Radio = x
					continue
				}
				if f.Check != nil {
					if err := f.Check(x); err != nil {
						t.Errorf("%q: %q refused %q: %v", title, label, x, err)
					}
				}
				*f.TextInput = x
			}
		}
		return nil
	})
	t.Cleanup(func() {
		if len(script) > 0 {
			t.Errorf("not asked: %+v", script)
		}
	})
	return q
}

// questions: what a scripted run asked, by title.
type questions struct {
	offered map[string][]ui.Item
	another map[string]ui.Another
	fields  map[string][]ui.Field
}

func slicesIndex(fields []ui.Field, label string) int {
	for i, f := range fields {
		if f.Label == label {
			return i
		}
	}
	return -1
}

// The choice offers what the box does not have yet, each with its visibility and default branch.
func TestTheWizardChoosesARepositoryNotOnTheBox(t *testing.T) {
	asks := scriptAsks(t, asked{title: "Which repository?", pick: "acme/web"})
	got, err := repos.PickRepository(context.Background(), &cli.Env{}, someCandidates())
	if err != nil || got.Slug != "acme/web" || got.Base != "trunk" {
		t.Fatalf("%+v %v", got, err)
	}
	items := asks.offered["Which repository?"]
	if len(items) != 26 || items[25].Name+" | "+items[25].Note != "acme/web | private · trunk" || items[0].Note != "public · main" {
		t.Errorf("%+v", items)
	}
	for _, it := range items {
		if it.Name == "acme/site" {
			t.Error("a repository on the box was offered")
		}
	}
	all := &repos.Candidates{Repos: []box.Candidate{{Slug: "acme/site", Base: "main", Managed: true}}}
	if _, err := repos.PickRepository(context.Background(), &cli.Env{}, all); err == nil || !strings.Contains(err.Error(), "on this box already") {
		t.Errorf("all on the box: %v", err)
	}
}

// The list ends with a row that takes a repository typed by its owner/name (the box checks its access): one the list
// lacks, as a list the repo host cut at its first 500 says; one of the list's, typed, is that one; one on the box is
// refused.
func TestTheWizardTakesATypedRepository(t *testing.T) {
	asks := scriptAsks(t, asked{title: "Which repository?", typed: "zed/far-away"})
	got, err := repos.PickRepository(context.Background(), &cli.Env{}, someCandidates())
	another := asks.another["Which repository?"]
	if err != nil || got.Slug != "zed/far-away" || another.Note != "type its owner/name" || another.Check("no-slash") == nil {
		t.Fatalf("%+v %v %+v", got, err, another)
	}
	cands := someCandidates()
	cands.Truncated = true
	asks = scriptAsks(t, asked{title: "Which repository?", typed: "ACME/web"})
	if got, err := repos.PickRepository(context.Background(), &cli.Env{}, cands); err != nil || got.Slug != "acme/web" || got.Base != "trunk" {
		t.Errorf("typed, one of the list's: %+v %v", got, err)
	}
	if note := asks.another["Which repository?"].Note; note != "type its owner/name (only the first 27 are listed)" {
		t.Errorf("%q", note)
	}
	scriptAsks(t, asked{title: "Which repository?", typed: "ACME/site"})
	if _, err := repos.PickRepository(context.Background(), &cli.Env{}, cands); err == nil || err.Error() != "acme/site is on this box already. Run abox repos list to see it" {
		t.Errorf("typed, on the box: %v", err)
	}
}

const (
	down = "\x1b[B"
	end  = "\x1b[F"
)

var escape = regexp.MustCompile(`\x1b\[[0-9;?<>=$]*[a-zA-Z~]`)

// screen: what a terminal shows of drawn text, its escapes gone.
func screen(drawn string) string { return escape.ReplaceAllString(drawn, "") }

// onTerminal: the harness's standard input and error are a terminal's, typed the keys.
func onTerminal(h *clitest.Harness, keys string) {
	h.Env.InTTY, h.Env.ErrTTY, h.Env.In = true, true, strings.NewReader(keys)
	h.Env.TermErr = h.Env.Err
}

// On a terminal the choice is drawn and answered with the keys; Esc cancels.
func TestTheRepositoryIsChosenOnTheTerminal(t *testing.T) {
	h := clitest.New(nil)
	onTerminal(h, down+"\r")
	got, err := repos.PickRepository(context.Background(), h.Env, someCandidates())
	if err != nil || got.Slug != "acme/svc-01" || !strings.Contains(screen(h.Err.String()), "Which repository?  acme/svc-01") {
		t.Fatalf("%+v %v %q", got, err, h.Err.String())
	}
	h = clitest.New(nil)
	onTerminal(h, "\x1b")
	if _, err := repos.PickRepository(context.Background(), h.Env, someCandidates()); !errors.Is(err, ui.ErrCancelled) {
		t.Errorf("esc: %v", err)
	}
}
