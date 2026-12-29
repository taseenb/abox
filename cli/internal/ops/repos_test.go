package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The box's steps are a fake, as in config_test.go. Values never appear in an answer, an audit line or a command line.

func (w *credWorld) planThenApply(op, args string) (*Planned, *ConfigApplied) {
	w.t.Helper()
	p := w.plan(op, strings.TrimSuffix(args, "}")+`,"step":"plan"}`)
	a, line := w.ask(op, strings.TrimSuffix(args, "}")+`,"step":"apply","digest":"`+p.Digest+`"}`)
	if !a.OK {
		w.t.Fatalf("%s apply: %s", op, line)
	}
	return p, a.Result.(*ConfigApplied)
}

func allArgs(args map[string]any) string {
	var out []string
	for k, v := range args {
		out = append(out, fmt.Sprintf("%s=%v", k, v))
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func (w *credWorld) repos() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "repos"))))
}

// bindHost serves f as the box's repo host (its socket in /run/abox-svc/repo-host-1): what the wizard and repos add read.
func (w *credWorld) bindHost(f *contracttest.RepoHostFake) {
	w.t.Helper()
	contracttest.BindRepoHost(w.t, w.d.P.Root, f)
}

func TestARepositoryIsAddedChangedAndRemoved(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	f := (&fakeApply{}).on(w)
	a, line := w.ask("repos.list", `null`)
	if !a.OK || a.Result.(*ReposList).File != w.adminFile() || len(a.Result.(*ReposList).Repos) != 0 {
		t.Fatalf("%s", line)
	}

	p := w.plan("repos.add", `{"slug":"o/r","setup":["npm ci"],"step":"plan"}`)
	if p.Repo == nil || *p.Repo != (RepoProbe{Slug: "o/r", Base: "main"}) || w.adminText() != adminBefore || w.backups() != nil ||
		len(f.sources) != 0 {
		t.Fatalf("the plan: %+v %q", p.Repo, w.adminText())
	}
	_, applied := w.planThenApply("repos.add", `{"slug":"o/r","setup":["npm ci"]}`)
	if applied.Repo == nil || applied.Repo.Base != "main" || len(f.sources) != 1 || len(w.backups()) != 1 {
		t.Fatalf("the apply: %+v", applied)
	}
	if got := w.repos(); !strings.Contains(got, `"slug":"o/r","base":"main"`) || !strings.Contains(got, `"setup":["npm ci"]`) {
		t.Fatalf("the entry: %s", got)
	}
	a, line = w.ask("repos.list", `null`)
	if l := a.Result.(*ReposList); !a.OK || len(l.Repos) != 1 || l.Repos[0].Slug != "o/r" || l.Repos[0].Deployed ||
		l.Repos[0].Values != 0 || !strings.Contains(string(l.Repos[0].Entry), `"base":"main"`) {
		t.Errorf("repos.list: %s", line)
	}
	if p := w.plan("repos.add", `{"slug":"O/R","step":"plan"}`); p.Repo.Slug != "O/R" || !strings.Contains(w.repos(), `"setup":["npm ci"]`) {
		t.Errorf("a second o/r: %+v", p.Repo)
	}

	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"base":"dev","max_parallel_runs":2,"test":["npm test"]}}`)
	if got := w.repos(); !strings.Contains(got, `"base":"dev"`) || !strings.Contains(got, `"max_parallel_runs":2`) ||
		!strings.Contains(got, `"test":["npm test"]`) || !strings.Contains(got, `"setup":["npm ci"]`) {
		t.Fatalf("repos.set: %s", got)
	}
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"max_parallel_runs":null,"enabled":false}}`)
	if got := w.repos(); strings.Contains(got, "max_parallel_runs") || !strings.Contains(got, `"enabled":false`) {
		t.Fatalf("repos.set null: %s", got)
	}
	for args, kind := range map[string]Kind{
		`{"slug":"o/r","fields":{},"step":"plan"}`:                          KindBadRequest,
		`{"slug":"o/r","fields":{"max_parallel_runs":0},"step":"plan"}`:     KindBadRequest,
		`{"slug":"o/r","fields":{"max_parallel_runs":"2"},"step":"plan"}`:   KindBadRequest,
		`{"slug":"o/r","fields":{"color":"red"},"step":"plan"}`:             KindBadRequest,
		`{"slug":"not-a-slug","fields":{"base":"dev"},"step":"plan"}`:       KindBadRequest,
		`{"slug":"o/missing","fields":{"base":"dev"},"step":"plan"}`:        KindRefused,
		`{"slug":"o/r","fields":{"base":"dev"},"step":"apply"}`:             KindBadRequest,
		`{"slug":"o/r","fields":{"base":"dev"},"step":"apply","digest":""}`: KindBadRequest,
	} {
		if a, line := w.ask("repos.set", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}

	if a, line := w.ask("repos.set", `{"slug":"o/r","fields":{"timeout_min":-1},"step":"plan"}`); !a.OK ||
		a.Result.(*Planned).Plan.Valid || a.Result.(*Planned).Digest != "" || problemWords(a.Result.(*Planned).Plan.Problems) == "" {
		t.Errorf("a timeout of -1: %s", line)
	}

	if a, line := w.ask("repos.remove", `{"slug":"o/missing","step":"plan"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("removing what is not there: %s", line)
	}
	w.planThenApply("repos.remove", `{"slug":"o/r"}`)
	if got := w.repos(); got != "[]" {
		t.Errorf("repos.remove: %s", got)
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	want := []string{
		"repos.add ok slug=o/r step=plan", "repos.add ok slug=o/r step=apply", "repos.add ok slug=O/R step=plan", "repos.set ok fields=base,test,max_parallel_runs slug=o/r step=plan",
		"repos.set refused slug=o/r step=plan", "repos.set refused fields=base step=plan",
		"repos.remove ok slug=o/r step=apply",
	}
	for _, line := range want {
		if !strings.Contains(strings.Join(steps, "\n"), line) {
			t.Errorf("the audit has no %q: %v", line, steps)
		}
	}
	for _, s := range steps {
		if strings.Contains(s, "npm") || strings.Contains(s, "dev") {
			t.Errorf("an audit line holds the request's values: %s", s)
		}
	}
}

// An addition's base is GitHub's default branch unless one is given; the repo host is asked at each step.
// agentd's five keys: absent unchanged, a value set, null back to the default (the key removed); a value
// of the wrong type is a bad request, one out of its rule is the plan's refusal.
func TestRepositorySetTakesAgentdsFiveKeys(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	w.planThenApply("repos.add", `{"slug":"o/r"}`)
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"new_thread_hint":false,"plan_first":true,"keep_plan":false,`+
		`"plan_folder":"docs/plans","handoff_tokens":400000}}`)
	got := w.repos()
	for _, want := range []string{`"new_thread_hint":false`, `"plan_first":true`, `"keep_plan":false`,
		`"plan_folder":"docs/plans"`, `"handoff_tokens":400000`} {
		if !strings.Contains(got, want) {
			t.Errorf("set: no %s in %s", want, got)
		}
	}
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"plan_first":null,"plan_folder":null,"handoff_tokens":null}}`)
	if got := w.repos(); strings.Contains(got, "plan_first") || strings.Contains(got, "plan_folder") ||
		strings.Contains(got, "handoff_tokens") || !strings.Contains(got, `"new_thread_hint":false,"keep_plan":false`) {
		t.Errorf("null: %s", got)
	}
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"new_thread_hint":null,"keep_plan":null}}`)
	if got := w.repos(); strings.Contains(got, "new_thread_hint") || strings.Contains(got, "keep_plan") {
		t.Errorf("null booleans: %s", got)
	}
	for _, args := range []string{
		`{"slug":"o/r","fields":{"plan_first":"yes"},"step":"plan"}`,
		`{"slug":"o/r","fields":{"keep_plan":1},"step":"plan"}`,
		`{"slug":"o/r","fields":{"plan_folder":""},"step":"plan"}`,
		`{"slug":"o/r","fields":{"plan_folder":7},"step":"plan"}`,
		`{"slug":"o/r","fields":{"handoff_tokens":0},"step":"plan"}`,
		`{"slug":"o/r","fields":{"handoff_tokens":1.5},"step":"plan"}`,
	} {
		if a, line := w.ask("repos.set", args); a.OK || a.Error.Kind != KindBadRequest {
			t.Errorf("%s: %s", args, line)
		}
	}
	for args, key := range map[string]string{
		`{"slug":"o/r","fields":{"handoff_tokens":5},"step":"plan"}`:         "handoff_tokens",
		`{"slug":"o/r","fields":{"plan_folder":"../out"},"step":"plan"}`:     "plan_folder",
		`{"slug":"o/r","fields":{"plan_folder":".git/plans"},"step":"plan"}`: "plan_folder",
	} {
		a, line := w.ask("repos.set", args)
		if !a.OK || a.Result.(*Planned).Plan.Valid || a.Result.(*Planned).Digest != "" ||
			!strings.Contains(problemWords(a.Result.(*Planned).Plan.Problems), key) {
			t.Errorf("%s: %s", args, line)
		}
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	if all := strings.Join(steps, "\n"); !strings.Contains(all,
		"repos.set ok fields=new_thread_hint,plan_first,keep_plan,plan_folder,handoff_tokens slug=o/r step=apply") ||
		strings.Contains(all, "docs/plans") {
		t.Errorf("the audit: %v", steps)
	}
}

func TestAnAdditionAsksGitHub(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	host := &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "trunk", CanPush: true, Private: true},
		{Slug: "o/r2", DefaultBranch: "trunk", CanPush: true}, {Slug: "o/ro", DefaultBranch: "trunk"}}, SlugErrors: map[string]contracttest.FakeError{"o/gone": {Kind: "refused",
		Error: "gh api repos/o/gone failed: HTTP 403"}}}
	w.bindHost(host)

	p, applied := w.planThenApply("repos.add", `{"slug":"o/r"}`)
	want := RepoProbe{Slug: "o/r", Base: "trunk", Probed: true, Visibility: "private"}
	if p.Repo == nil || *p.Repo != want || applied.Repo == nil || *applied.Repo != want {
		t.Fatalf("the probe: %+v %+v", p.Repo, applied.Repo)
	}
	if got := w.repos(); !strings.Contains(got, `"slug":"o/r","base":"trunk"`) {
		t.Errorf("the entry: %s", got)
	}
	if n := strings.Count(strings.Join(host.Seen(), "\n"), "GET /repo?slug=o%2Fr"); n != 2 {
		t.Errorf("GitHub was asked %d times, not at each step", n)
	}

	if p := w.plan("repos.add", `{"slug":"o/r2","base":"release","step":"plan"}`); p.Repo.Base != "release" || !p.Repo.Probed {
		t.Errorf("a base given: %+v", p.Repo)
	}

	before := w.adminText()
	a, line := w.ask("repos.add", `{"slug":"o/gone","step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "the repo host refused o/gone (gh api repos/o/gone failed: HTTP 403), so nothing was changed" {
		t.Errorf("a refused repository: %s", line)
	}
	a, line = w.ask("repos.add", `{"slug":"o/none","step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "the repo host refused o/none, because the box's credential sees no such repository. Nothing was changed" {
		t.Errorf("a repository GitHub does not have: %s", line)
	}
	// one the box cannot push to: refused, who the credential acts as and the fix in the answer
	a, line = w.ask("repos.add", `{"slug":"o/ro","step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "refused o/ro. The box's token acts as abox-test-bot, and abox-test-bot cannot push to o/ro. "+
		"Give abox-test-bot write access to o/ro. Nothing was changed") {
		t.Errorf("a read-only repository: %s", line)
	}
	if w.adminText() != before {
		t.Errorf("a refused repository wrote")
	}
}

// The repo host's refusal (not installed, with the link) is in the answer, not only on the helper's quiet output.
func TestARepositoryTheAppDoesNotReachSaysWhy(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	refusal := "the GitHub App is not installed on o/away: https://github.com/apps/abox-test/installations/new"
	w.bindHost(&contracttest.RepoHostFake{Health: contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"},
		SlugErrors: map[string]contracttest.FakeError{"o/away": {Kind: "refused", Error: refusal}}})

	a, line := w.ask("repos.inspect", `{"slug":"o/away"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != refusal {
		t.Errorf("the inspection: %s", line)
	}
	before := w.adminText()
	a, line = w.ask("repos.add", `{"slug":"o/away","step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "the repo host refused o/away ("+refusal+"), so nothing was changed" {
		t.Errorf("the addition: %s", line)
	}
	if w.adminText() != before {
		t.Errorf("a refused repository wrote")
	}
}

// What changes what the agents work on needs a fresh login.
func TestWhatTheAgentsWorkOnNeedsAFreshLogin(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	w.d.Actor.LoginAt = clitest.Now.Add(-FreshLogin - time.Minute)
	for op, args := range map[string]string{
		"repos.add":     `{"slug":"o/r","step":"plan"}`,
		"repos.remove":  `{"slug":"o/r","step":"plan"}`,
		"secret.put":    `{"repo":"o/r","values":[{"name":"APP_MODE","class":"plain","value":"x"}]}`,
		"secret.remove": `{"repo":"o/r","name":"APP_MODE"}`,
		// what reaches the agents: a repository enabled, a provider's address, a plugin in the server that holds the
		// keys, an extension's endpoint
		"repos.set":           `{"slug":"o/missing","fields":{"enabled":true},"step":"plan"}`,
		"config.replace":      `{"text":"{}","step":"plan"}`,
		"config.restore":      `{"name":"config.json.bak","step":"plan"}`,
		"harness.files_write": `{"kind":"plugin","name":"p","text":"","step":"plan"}`,
		"ext.add":             `{"name":"docker","step":"plan"}`,
	} {
		if a, line := w.ask(op, args); a.OK || a.Error.Kind != KindFreshLogin {
			t.Errorf("%s: %s", op, line)
		}
	}
	for op, args := range map[string]string{
		"repos.list":  `null`,
		"secret.list": `{}`,
		"config.read": `null`,
	} {
		if a, line := w.ask(op, args); !a.OK && a.Error.Kind == KindFreshLogin {
			t.Errorf("%s: %s", op, line)
		}
	}
}

// newValuesWorld lets the secrets proxy be brought up to date (its unit's template, ABOX_SRC, a succeeding systemctl).
func newValuesWorld(t *testing.T) *credWorld {
	t.Helper()
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := newModelWorldWith(t, map[string]string{"ABOX_SRC": src}, func(r *systest.FakeRunner) { r.On("systemctl") })
	if err := os.MkdirAll(filepath.Join(w.root, "etc", "systemd", "system"), 0o755); err != nil {
		t.Fatal(err)
	}
	return w
}

// A plain value goes to the agents' file, a secret is sealed on systemd-creds' standard input.
func TestARepositorysValuesArePutListedAndRemoved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.planThenApply("repos.add", `{"slug":"o/r"}`)
	var lines []string

	a, line := w.ask("secret.put", `{"repo":"o/r","values":[{"name":"APP_MODE","class":"plain","value":"staging"}]}`)
	lines = append(lines, line)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if r := a.Result.(*repoflow.PutResult); r.Repo != "o/r" || len(r.Put) != 1 || r.Put[0].Name != "APP_MODE" || r.Put[0].Class != "plain" ||
		r.Put[0].Replaced || r.ProxyRestarted {
		t.Errorf("the plain value: %s", line)
	}
	env, err := os.ReadFile(box.RepoEnvFile(w.d.P, "o/r"))
	if err != nil || !strings.Contains(string(env), "APP_MODE=staging") {
		t.Errorf("the agents' file: %v %q", err, env)
	}

	a, line = w.ask("secret.put", `{"repo":"o/r","values":[{"name":"ACME_TOKEN","class":"secret","value":"`+fixtureKey+
		`","hosts":["api.example.com"]}]}`)
	lines = append(lines, line)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if r := a.Result.(*repoflow.PutResult); len(r.Put) != 1 || r.Put[0].Class != "secret" || len(r.Put[0].Hosts) != 1 ||
		!r.ProxyRestarted {
		t.Errorf("the secret: %s", line)
	}
	w.sealedOnStdin(fixtureKey)
	if env, _ := os.ReadFile(box.RepoEnvFile(w.d.P, "o/r")); strings.Contains(string(env), fixtureKey) {
		t.Errorf("a secret's value reached the agents' file")
	}

	a, line = w.ask("secret.list", `{"repo":"O/R"}`)
	lines = append(lines, line)
	if l := a.Result.(*ValuesList); !a.OK || len(l.Values) != 2 || l.Values[0].Name != "ACME_TOKEN" ||
		l.Values[0].Hosts[0] != "api.example.com" || l.Values[1].Name != "APP_MODE" || l.Values[1].CreatedAt == "" {
		t.Errorf("secret.list: %s", line)
	}
	if a, line := w.ask("secret.list", `{"repo":"o/other"}`); !a.OK || len(a.Result.(*ValuesList).Values) != 0 {
		t.Errorf("another repository's: %s", line)
	}
	if a, line := w.ask("secret.list", `{"repo":"nope"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("a bad slug: %s", line)
	}
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(`{"repos": [{"slug": "O/R"}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, line = w.ask("repos.list", `null`)
	lines = append(lines, line)
	if l := a.Result.(*ReposList); !a.OK || len(l.Repos) != 1 || l.Repos[0].Values != 2 || !l.Repos[0].Deployed {
		t.Errorf("repos.list's count: %s", line)
	}

	a, line = w.ask("secret.remove", `{"repo":"o/r","name":"APP_MODE"}`)
	lines = append(lines, line)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if env, _ := os.ReadFile(box.RepoEnvFile(w.d.P, "o/r")); strings.Contains(string(env), "APP_MODE") {
		t.Errorf("the agents' file kept the value removed: %q", env)
	}
	if a, line := w.ask("secret.remove", `{"repo":"o/r","name":"APP_MODE"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("a second removal: %s", line)
	}

	var got []string
	for _, e := range w.audit() {
		if strings.HasPrefix(e.Op, "secret.") {
			got = append(got, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
		}
	}
	if strings.Join(got, ";") != "secret.put ok repo=o/r values=APP_MODE=plain;secret.put ok repo=o/r values=ACME_TOKEN=secret;"+
		"secret.remove ok name=APP_MODE repo=o/r;secret.remove refused name=APP_MODE repo=o/r" {
		t.Errorf("the audit: %v", got)
	}
	w.swept(lines...)
}

func TestValuesAreCheckedBeforeAnythingChanges(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	var lines []string
	value := func(v string) string { return `{"repo":"o/r","values":[` + v + `]}` }
	for args, want := range map[string]Kind{
		`{"repo":"o/r","values":[]}`: KindBadRequest,
		value(`{"name":"A_KEY","class":"plain","value":"` + fixtureKey + `","hosts":["api.example.com"]}`):      KindBadRequest,
		value(`{"name":"A_KEY","class":"other","value":"` + fixtureKey + `"}`):                                  KindBadRequest,
		value(`{"name":"A_KEY","class":"secret"}`):                                                              KindBadRequest,
		`{"repo":"nope","values":[{"name":"A_KEY","class":"plain","value":"x"}]}`:                               KindBadRequest,
		value(`{"name":"lower key","class":"secret","value":"` + fixtureKey + `","hosts":["api.example.com"]}`): KindRefused,
		value(`{"name":"A_KEY","class":"secret","value":"` + fixtureKey + `","hosts":["*.vercel.app"]}`):        KindRefused,
		value(`{"name":"A_KEY","class":"secret","value":"` + fixtureKey + `"}`):                                 KindRefused,
		value(`{"name":"A_KEY","class":"plain","value":"x"},{"name":"B_KEY","class":"secret","value":"` + fixtureKey +
			`","hosts":["127.0.0.1"]}`): KindRefused,
	} {
		a, line := w.ask("secret.put", args)
		lines = append(lines, line)
		if a.OK || a.Error.Kind != want {
			t.Errorf("%s: %s", strings.ReplaceAll(args, fixtureKey, "KEY"), line)
		}
	}
	if a, line := w.ask("secret.list", `{}`); !a.OK || len(a.Result.(*ValuesList).Values) != 0 {
		t.Errorf("a refusal put a value: %s", line)
	}
	if _, err := os.Stat(box.RepoEnvFile(w.d.P, "o/r")); !os.IsNotExist(err) {
		t.Errorf("a refusal wrote the agents' file: %v", err)
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			t.Errorf("a refusal sealed: %s", c)
		}
	}
	w.swept(lines...)
}
