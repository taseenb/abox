package repos

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/ui"
)

// askFields asks slug's fields in one form on e's terminal, each holding its current value: the ones changed.
func askFields(ctx context.Context, e *cli.Env, slug string) (box.RepoFields, error) {
	var f box.RepoFields
	_, a, err := repoflow.Start(ctx, &e.Env, "no admin configuration at FILE. Run the installer first")
	if err != nil {
		return f, err
	}
	doc, err := repoflow.ReadAdmin(&e.Env, a.File)
	if err != nil {
		return f, err
	}
	cur, timeout, ok := entryOf(doc, slug)
	if !ok {
		return f, fmt.Errorf("%s is not configured. Run abox repos add %s to add it", slug, slug)
	}
	runs := ""
	if n, ok := cur.MaxParallelRuns.Int(); ok {
		runs = strconv.Itoa(n)
	}
	base, enabled, minutes, limit := cur.Base, cur.Enabled(), timeout, runs
	setup, test := strings.Join(cur.Setup, " && "), strings.Join(cur.Test, " && ")
	was := keysOf(cur)
	k := was
	err = asksOf(e).form(ctx, slug,
		ui.Field{Label: "Base branch", TextInput: &base, Check: checkBranch},
		ui.Field{Label: "Setup commands", TextInput: &setup, Placeholder: "none"},
		ui.Field{Label: "Test commands", TextInput: &test, Placeholder: "none"},
		ui.Field{Label: "Enabled", Confirm: &enabled},
		ui.Field{Label: "Time limit of a run (minutes)", TextInput: &minutes, Check: wholeFrom(1, timeout == "")},
		ui.Field{Label: "Runs at once", TextInput: &limit, Placeholder: "default (1)", Check: wholeFrom(1, true)},
		ui.Field{Label: "Harness", Radio: &k.harness, Options: harnessWords(doc, was.harness)},
		ui.Field{Label: "Hint on new issues", Radio: &k.hint, Options: toggleWords},
		ui.Field{Label: "Plan first", Radio: &k.planFirst, Options: toggleWords},
		ui.Field{Label: "Keep the plan", Radio: &k.keepPlan, Options: toggleWords},
		ui.Field{Label: "Plan folder", TextInput: &k.folder, Placeholder: unset, Check: checkFolder},
		ui.Field{Label: "Hand off at (tokens)", TextInput: &k.tokens, Placeholder: unset, Check: checkTokens})
	if err != nil {
		return f, err
	}
	k.changes(was, &f)
	if base = strings.TrimSpace(base); base != cur.Base {
		f.Base = &base
	}
	if strings.TrimSpace(setup) != strings.Join(cur.Setup, " && ") {
		cmds := commandsOf(setup, cur.Setup)
		f.Setup = &cmds
	}
	if strings.TrimSpace(test) != strings.Join(cur.Test, " && ") {
		cmds := commandsOf(test, cur.Test)
		f.Test = &cmds
	}
	if enabled != cur.Enabled() {
		f.Enabled = &enabled
	}
	if minutes = strings.TrimSpace(minutes); minutes != timeout {
		n, _ := strconv.Atoi(minutes)
		f.TimeoutMin = &n
	}
	if limit = strings.TrimSpace(limit); limit != runs {
		n, _ := strconv.Atoi(limit) // none ("") is 0: the repository's own limit removed
		f.MaxParallelRuns = &n
	}
	return f, nil
}

// entryOf: slug's entry in the admin's config (names ignore case) and its time limit's words ("" when it has none).
func entryOf(doc any, slug string) (box.Repo, string, bool) {
	for _, r := range box.ConfigFrom(doc).Repos {
		if strings.EqualFold(r.Slug, slug) {
			return r, string(r.TimeoutMin()), true
		}
	}
	return box.Repo{}, "", false
}

// wholeFrom: a field's check of a whole number from least (empty: when it may be left out).
func wholeFrom(least int, empty bool) func(string) error {
	return func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" && empty {
			return nil
		}
		if n, err := strconv.Atoi(s); err != nil || n < least {
			return fmt.Errorf("a whole number from %d", least)
		}
		return nil
	}
}

// unset: a key's word in the form when the repository has none of its own (agentd's default, or its project's).
const unset = "default"

// toggleWords: a boolean key's choices in the form, as its flag takes them.
var toggleWords = []string{"true", "false", unset}

// keys: the harness and agentd's five keys as the form holds them, each its words (unset: none of its own).
type keys struct {
	harness, hint, planFirst, keepPlan, folder, tokens string
}

// keysOf: cur's keys as written.
func keysOf(cur box.Repo) keys {
	toggle := func(on *bool) string {
		if on == nil {
			return unset
		}
		return strconv.FormatBool(*on)
	}
	k := keys{harness: cur.Harness, hint: toggle(cur.NewThreadHint()), planFirst: toggle(cur.PlanFirst()),
		keepPlan: toggle(cur.KeepPlan()), folder: cur.PlanFolder(), tokens: string(cur.HandoffTokens)}
	for _, w := range []*string{&k.harness, &k.folder, &k.tokens} {
		if *w == "" {
			*w = unset
		}
	}
	return k
}

// changes: the keys k changed from was, in f; a key left as it was writes nothing.
func (k keys) changes(was keys, f *box.RepoFields) {
	if k.harness != was.harness {
		id := k.harness
		if id == unset {
			id = "" // the project's, else the default
		}
		f.Harness = &id
	}
	for _, t := range []struct {
		now, was string
		to       **box.Toggle
	}{{k.hint, was.hint, &f.NewThreadHint}, {k.planFirst, was.planFirst, &f.PlanFirst},
		{k.keepPlan, was.keepPlan, &f.KeepPlan}} {
		if t.now != t.was {
			v := map[string]box.Toggle{"true": box.ToggleOn, "false": box.ToggleOff}[t.now] // unset: ToggleDefault
			*t.to = &v
		}
	}
	if folder := word(k.folder); folder != word(was.folder) {
		f.PlanFolder = &folder
	}
	if tokens := word(k.tokens); tokens != word(was.tokens) {
		n, _ := strconv.Atoi(tokens) // unset ("") is 0: the key removed
		f.HandoffTokens = &n
	}
}

// word: a text key's answer, "" when unset (empty or "default").
func word(s string) string {
	if s = strings.TrimSpace(s); s == unset {
		return ""
	}
	return s
}

// harnessWords: the harness's choices: unset, then the harnesses the doc installs (and current, when it does not).
func harnessWords(doc any, current string) []string {
	words := []string{unset}
	for _, x := range box.ConfigFrom(doc).Extensions {
		if box.IsHarness(x.ID) && !slices.Contains(words, x.ID) {
			words = append(words, x.ID)
		}
	}
	if !slices.Contains(words, current) {
		words = append(words, current)
	}
	return words
}

func checkFolder(s string) error {
	if s = word(s); s != "" && !box.ValidPlanFolder(s) {
		return fmt.Errorf("a relative folder such as plans, or %s", unset)
	}
	return nil
}

func checkTokens(s string) error {
	if s = word(s); s == "" {
		return nil
	}
	if n, err := strconv.Atoi(s); err != nil || n < box.MinHandoffTokens || n > box.MaxHandoffTokens {
		return fmt.Errorf("a whole number from %d to %d, or %s", box.MinHandoffTokens, box.MaxHandoffTokens, unset)
	}
	return nil
}
