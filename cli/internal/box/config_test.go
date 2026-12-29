package box_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

type vector = box.Vector

func loadVectors(t *testing.T) []vector { return box.LoadVectors(t) }

func validate(t *testing.T, c vector) []box.Problem {
	t.Helper()
	doc, err := box.ParseDoc(c.Doc)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return box.Validate(doc)
}

// ABOX_GOLDEN_UPDATE=1 rewrites every case's cli answer; review the diff before committing.
func TestTheValidatorSaysWhatTheVectorsRecorded(t *testing.T) {
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		updateVectors(t)
	}
	for _, c := range loadVectors(t) {
		if c.CLI == nil {
			t.Errorf("%s: no cli answer (ABOX_GOLDEN_UPDATE=1 records it)", c.Name)
			continue
		}
		got, want := validate(t, c), *c.CLI
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			t.Errorf("%s:\n got %s\nwant %s", c.Name, gotJSON, wantJSON)
		}
	}
}

func updateVectors(t *testing.T) {
	t.Helper()
	file := box.ReadVectors(t)
	for i, whole := range box.LoadVectors(t) {
		got := validate(t, whole)
		if got == nil {
			got = []box.Problem{}
		}
		file.Cases[i].CLI = &got
	}
	box.WriteVectors(t, file)
}

func TestTheLimitDefaultsAreTheRunners(t *testing.T) {
	file := box.ReadVectors(t)
	var want map[string]any
	if err := json.Unmarshal(file.LimitDefaults, &want); err != nil {
		t.Fatal(err)
	}
	ours, _ := json.Marshal(box.LimitDefaults)
	var got map[string]any
	_ = json.Unmarshal(ours, &got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("box.LimitDefaults = %s, the vector %s", ours, file.LimitDefaults)
	}
	if len(box.LimitDefaults) != len(box.LimitKeys) {
		t.Errorf("%d defaults for %d keys", len(box.LimitDefaults), len(box.LimitKeys))
	}
	for _, k := range box.LimitKeys {
		if _, ok := box.LimitDefaults[k]; !ok {
			t.Errorf("no default for %s", k)
		}
	}
}

// openAgreement lists cases the CLI accepts and the runner refuses, still to fix; each fix removes its cases.
var openAgreement = map[string]bool{}

func TestWhatTheCLIAcceptsTheRunnerAccepts(t *testing.T) {
	var open []string
	for _, c := range loadVectors(t) {
		accepted := len(validate(t, c)) == 0
		switch {
		case accepted && c.Runner != nil && c.Divergence == "" && !openAgreement[c.Name]:
			t.Errorf("%s: the CLI accepts it and the runner refuses it (%q)", c.Name, *c.Runner)
		case openAgreement[c.Name] && !(accepted && c.Runner != nil):
			t.Errorf("%s: not an open case: take it off openAgreement", c.Name)
		}
		if accepted && c.Runner != nil {
			open = append(open, c.Name)
		}
	}
	sort.Strings(open)
	t.Logf("cases the CLI accepts and the runner refuses: %q", open)
}

func TestTheReservedNameRule(t *testing.T) {
	reserved := map[string]bool{
		"PATH": true, "HOME": true, "SHELL": true, "USER": true, "LOGNAME": true, "PWD": true, "TMPDIR": true, "LANG": true,
		"TERM": true, "CREDENTIALS_DIRECTORY": true, "GH_TOKEN": true, "GITHUB_TOKEN": true, "GH_ENTERPRISE_TOKEN": true,
		"LD_PRELOAD": true, "OPENCODE_SERVER_PASSWORD": true, "ABOX_TREE": true, "NODE_OPTIONS": true, "XDG_DATA_HOME": true,
		"OPENCODE_": true, "OPENCODE_API_KEY": true, "P_API_KEY": false, "ANTHROPIC_BASE_URL": true, "CLAUDE_CONFIG_DIR": true, "MY_KEY": false, "PATHX": false, "XDG": false, "LD": false, "_X": false,
		"GROQ_API_KEY": false,
	}
	for n, want := range reserved {
		doc, err := box.ParseDoc([]byte(`{"schema_version": 4, "admin_user": "a", "repos": [], "providers": {"p": {"env": ["` + n + `"]}}, "limits": {}}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := len(box.Validate(doc)) > 0; got != want {
			t.Errorf("%s: the validator says reserved=%v, want %v", n, got, want)
		}
	}
}

func TestTheSlugRule(t *testing.T) {
	taken := []string{"o/r", "github/.github", "Some-Org9/repo_name.v2-x", "o/-r", strings.Repeat("a", 39) + "/r",
		"o/" + strings.Repeat("n", 100)}
	refused := []string{"-o/r", "o-/r", "o--x/r", "o_x/r", "o.x/r", strings.Repeat("a", 40) + "/r", "o/.",
		"o/..", "../..", "o/r.git", "o/r.GIT", "o/" + strings.Repeat("n", 101), "/r", "o/", "o", "o/r/x", "o/r\n", "ö/r", " o/r", ""}
	for _, s := range taken {
		if !box.ValidRepoSlug(s) {
			t.Errorf("%q: a slug, and it is refused", s)
		}
	}
	for _, s := range refused {
		if box.ValidRepoSlug(s) {
			t.Errorf("%q: no slug, and it is taken", s)
		}
	}
}

func TestProblemPathsInOneStyle(t *testing.T) {
	for in, want := range map[string]string{"": "", "repos": "repos", "repos.0.aa": "repos[0].aa", "repos[1].slug": "repos[1].slug",
		"limits.max_parallel_runs": "limits.max_parallel_runs", "a.12.b.3": "a[12].b[3]"} {
		if got := box.NormalPath(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]box.Problem{
		"repos.0.x: unknown key":         {Path: "repos[0].x", Message: "unknown key"},
		"config root must be an object":  {Message: "config root must be an object"},
		"the catalog has problems: none": {Message: "the catalog has problems: none"},
	} {
		if got := box.ProblemOf(in); got != want {
			t.Errorf("%q: %+v", in, got)
		}
	}
	for url, want := range map[string]bool{"https://u:p@h/v1": true, "https://u@h": true, "https://h/v1?u=a@b": false,
		"https://h/#a@b": false, "https://h": false, "not a url": false} {
		if box.URLHasUserinfo(url) != want {
			t.Errorf("%q: %v", url, !want)
		}
	}
}

// A repository's base is held to agentd's rule (runner/src/workspace-proto.ts isBranchName).
func TestTheBaseIsABranchName(t *testing.T) {
	for base, want := range map[string]bool{
		"main": true, "release/0.13": true, "feat/a-b_c": true,
		"-x": false, "a..b": false, "a b": false, "a~1": false, "a:b": false, "x.lock": false, "a/": false, "a.": false,
		".a": false, "a/.b": false, "a@{1}": false, "@": false, "": false, "a\tb": false,
	} {
		doc, err := box.ParseDoc([]byte(`{"schema_version":4,"admin_user":"a","repos":[{"slug":"o/r","base":` +
			strings.TrimSpace(mustJSON(t, base)) + `,"setup":"","test":"","enabled":true}],"providers":{},"limits":{}}`))
		if err != nil {
			t.Fatal(err)
		}
		bad := false
		for _, p := range box.Validate(doc) {
			if p.Path == "repos[0].base" {
				bad = true
			}
		}
		if bad == want {
			t.Errorf("base %q: refused=%v, want accepted=%v", base, bad, want)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The stalled-run limits: stall_min and max_run_min numbers >= 0 (0 turns each off), stall_nudge a boolean.
func TestTheStalledRunLimitsAreChecked(t *testing.T) {
	config := func(limits string) []box.Problem {
		doc, err := box.ParseDoc([]byte(`{"schema_version":4,"admin_user":"a","harness":"opencode","repos":[],"limits":` + limits +
			`,"extensions":{"github":{},"opencode":{"models":{"default":"p/m"}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		return box.Validate(doc)
	}
	if p := config(`{"stall_min":0,"max_run_min":0,"stall_nudge":false}`); len(p) != 0 {
		t.Fatalf("0 and false: %v", p)
	}
	for limits, path := range map[string]string{
		`{"stall_min":-1}`: "limits.stall_min", `{"stall_min":-0.5}`: "limits.stall_min", `{"stall_min":"10"}`: "limits.stall_min",
		`{"max_run_min":-1}`: "limits.max_run_min", `{"max_run_min":-0.5}`: "limits.max_run_min", `{"max_run_min":"60"}`: "limits.max_run_min",
		`{"stall_nudge":"no"}`: "limits.stall_nudge",
	} {
		if p := config(limits); len(p) != 1 || p[0].Path != path {
			t.Errorf("%s: %v", limits, p)
		}
	}
}
