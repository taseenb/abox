package box

import (
	"strings"
	"testing"
)

// SetRepoFields changes only the fields given: an empty list clears commands, 0 removes the limit.
func TestSetRepoFieldsKeepsWhatItIsNotTold(t *testing.T) {
	src := `{"repos": [
  {"slug": "acme/web", "base": "main", "setup": ["npm ci"], "test": [], "timeout_min": 60, "enabled": true,
   "max_parallel_runs": 2},
  {"slug": "acme/api", "base": "main", "setup": [], "test": [], "timeout_min": 60, "enabled": true}
]}`
	parse := func() any {
		doc, err := ParseDoc([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	no := false
	list := func(l ...string) *[]string { return &l }
	for _, c := range []struct {
		name string
		f    RepoFields
		want string
	}{
		{"base", RepoFields{Base: str("develop")},
			`{"slug":"acme/web","base":"develop","setup":["npm ci"],"test":[],"timeout_min":60,"enabled":true,"max_parallel_runs":2}`},
		{"commands", RepoFields{Setup: list(), Test: list("make test", "make lint")},
			`{"slug":"acme/web","base":"main","setup":[],"test":["make test","make lint"],"timeout_min":60,"enabled":true,"max_parallel_runs":2}`},
		{"numbers", RepoFields{Enabled: &no, TimeoutMin: num(90), MaxParallelRuns: num(0)},
			`{"slug":"acme/web","base":"main","setup":["npm ci"],"test":[],"timeout_min":90,"enabled":false}`},
	} {
		doc := parse()
		found, ok := EditConfig(doc).SetRepoFields("ACME/web", c.f)
		if !found || !ok {
			t.Fatalf("%s: found %v ok %v", c.name, found, ok)
		}
		list, _ := FieldOf(doc, "repos").([]any)
		if got := strings.TrimSpace(string(FormatCompact(list[0]))); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		if FieldOf(list[1], "slug") != "acme/api" || len(list) != 2 {
			t.Errorf("%s: the other entry moved", c.name)
		}
	}
	if found, ok := EditConfig(parse()).SetRepoFields("acme/none", RepoFields{Base: str("x")}); found || !ok {
		t.Errorf("an unknown slug: found %v ok %v", found, ok)
	}
	bad, _ := ParseDoc([]byte(`{"repos": "x"}`))
	if _, ok := EditConfig(bad).SetRepoFields("acme/web", RepoFields{Base: str("x")}); ok {
		t.Error("repos that is not a list was changed")
	}
	if !(RepoFields{}).Empty() || (RepoFields{Enabled: &no}).Empty() {
		t.Error("Empty")
	}
}

// agentd's five keys: each set, then put back to its default (the key removed); nil leaves it.
func TestSetRepoFieldsSetsAndRemovesAgentdsKeys(t *testing.T) {
	doc, err := ParseDoc([]byte(`{"repos": [{"slug": "acme/web", "base": "main", "plan_first": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	toggle := func(v Toggle) *Toggle { return &v }
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	entry := func() string {
		list, _ := FieldOf(doc, "repos").([]any)
		return strings.TrimSpace(string(FormatCompact(list[0])))
	}
	set := func(f RepoFields) {
		if found, ok := EditConfig(doc).SetRepoFields("acme/web", f); !found || !ok || f.Empty() {
			t.Fatalf("found %v ok %v", found, ok)
		}
	}
	set(RepoFields{NewThreadHint: toggle(ToggleOff), PlanFirst: toggle(ToggleOff), KeepPlan: toggle(ToggleOn),
		PlanFolder: str("docs/plans"), HandoffTokens: num(400000)})
	want := `{"slug":"acme/web","base":"main","plan_first":false,"new_thread_hint":false,"keep_plan":true,"plan_folder":"docs/plans","handoff_tokens":400000}`
	if got := entry(); got != want {
		t.Errorf("set:\n got %s\nwant %s", got, want)
	}
	set(RepoFields{Base: str("dev")})
	if got := entry(); !strings.Contains(got, `"keep_plan":true,"plan_folder":"docs/plans","handoff_tokens":400000`) {
		t.Errorf("a base change moved the keys: %s", got)
	}
	set(RepoFields{NewThreadHint: toggle(ToggleDefault), PlanFirst: toggle(ToggleDefault), KeepPlan: toggle(ToggleDefault),
		PlanFolder: str(""), HandoffTokens: num(0)})
	if got := entry(); got != `{"slug":"acme/web","base":"dev"}` {
		t.Errorf("back to the defaults: %s", got)
	}
}
