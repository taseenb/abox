package box

import (
	"encoding/json"
	"strings"
	"testing"
)

// A project run: its run_started line names the project and every member; any member's --repo finds it.
func TestAProjectRunIsFoundByAnyOfItsRepositories(t *testing.T) {
	start := `{"ts":"2020-01-01T01:00:00Z","run_id":"p","repo":"o/r","thread":"o/r#1","stage":"run_started","project":"sh\u0007op","repos":["o/r","o/site",7]}`
	plain := `{"ts":"2020-01-01T02:00:00Z","run_id":"q","repo":"o/r","thread":"o/r#2","stage":"run_started"}`
	ledger := []byte(start + "\n" + plain + "\n")
	runs := Summarize(ledger, "o/site", ledgerNow)
	if len(runs) != 1 || runs[0].RunID != "p" || runs[0].Project != "sh?op" || strings.Join(runs[0].Repos, ",") != "o/r,o/site" {
		t.Fatalf("%+v", runs)
	}
	if got := Summarize(ledger, "o/r", ledgerNow); len(got) != 2 || got[1].Project != "" || got[1].Repos != nil {
		t.Fatalf("%+v", got)
	}
	for repo, want := range map[string]bool{"": true, "o/r": true, "o/site": true, "o/none": false} {
		if _, ok := RunStart([]byte(start), repo); ok != want {
			t.Errorf("RunStart(%q) = %v", repo, ok)
		}
	}
	if _, ok := RunStart([]byte(plain), "o/site"); ok {
		t.Error("a plain run of o/r is no run of o/site")
	}
	// a plain run's JSON has neither key
	b, _ := json.Marshal(Summarize([]byte(plain), "", ledgerNow)[0])
	if strings.Contains(string(b), "project") || strings.Contains(string(b), "repos") {
		t.Errorf("%s", b)
	}
}

// a slug is compared without case (o/Site configured, --repo o/site asked), and --project keeps the
// runs of the project (any case) only.
func TestTheRunFiltersIgnoreCase(t *testing.T) {
	start := `{"ts":"2020-01-01T01:00:00Z","run_id":"p","repo":"o/r","thread":"o/r#1","stage":"run_started","project":"shop","repos":["o/r","o/Site"]}`
	plain := `{"ts":"2020-01-01T02:00:00Z","run_id":"q","repo":"o/Site","thread":"o/Site#2","stage":"run_started"}`
	ledger := []byte(start + "\n" + plain + "\n")
	ids := func(runs []RunSummary) string {
		var out []string
		for _, r := range runs {
			out = append(out, r.RunID)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		f    RunFilter
		want string
	}{
		{RunFilter{Repo: "o/site"}, "p,q"},
		{RunFilter{Repo: "O/R"}, "p"},
		{RunFilter{Project: "shop"}, "p"},
		{RunFilter{Project: "SHOP"}, "p"},
		{RunFilter{Project: "tools"}, ""},
		{RunFilter{}, "p,q"},
	} {
		if got := ids(SummarizeOf(ledger, c.f, ledgerNow)); got != c.want {
			t.Errorf("%+v: %q, want %q", c.f, got, c.want)
		}
		_, a := RunStartOf([]byte(start), c.f)
		_, b := RunStartOf([]byte(plain), c.f)
		if got := (a && strings.Contains(c.want, "p")) || (b && strings.Contains(c.want, "q")); c.want != "" && !got || c.want == "" && (a || b) {
			t.Errorf("RunStartOf %+v: %v %v", c.f, a, b)
		}
	}
}

// One accessor for a run's repositories (repos ?? [repo], the origin first), and a plain run's summary as it was.
func TestARunsRepositoriesAreReposOrItsRepo(t *testing.T) {
	start := `{"ts":"2020-01-01T01:00:00Z","run_id":"p","repo":"o/r","thread":"o/r#1","stage":"run_started","project":"shop","repos":["o/r","o/site"]}`
	plain := `{"ts":"2020-01-01T02:00:00Z","run_id":"q","repo":"o/r","thread":"o/r#2","stage":"run_started"}`
	runs := Summarize([]byte(start+"\n"+plain+"\n"), "", ledgerNow)
	if len(runs) != 2 || strings.Join(runs[0].Repositories(), ",") != "o/r,o/site" || strings.Join(runs[1].Repositories(), ",") != "o/r" || runs[1].Repos != nil {
		t.Fatalf("%+v", runs)
	}
	for _, c := range []struct {
		r    RunSummary
		want string
	}{
		{RunSummary{Repo: "o/r", Repos: []string{"o/site", "o/r"}}, "o/r,o/site"},
		{RunSummary{Repo: nil}, ""},
		{RunSummary{Repo: nil, Repos: []string{"o/site"}}, "o/site"},
	} {
		if got := strings.Join(c.r.Repositories(), ","); got != c.want {
			t.Errorf("%+v: %q, want %q", c.r, got, c.want)
		}
	}
	if !(RunSummary{Repo: nil, Repos: []string{"o/Site"}}).Of("o/site") {
		t.Error("a member of a run with no origin is not found")
	}
}
