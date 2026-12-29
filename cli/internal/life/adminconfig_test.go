package life

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type adminWorld struct {
	t        *testing.T
	run      *systest.FakeRunner
	p        box.Paths
	root     string
	env      map[string]string
	a        *AdminConfig
	prompt   *systest.FakePrompter
	out, err bytes.Buffer
}

func newAdminWorld(t *testing.T) *adminWorld {
	t.Helper()
	root := t.TempDir()
	w := &adminWorld{t: t, run: &systest.FakeRunner{}, root: root, env: map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"},
		prompt: &systest.FakePrompter{}}
	p, err := box.PathsFromEnv(func(k string) string { return w.env[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(k string) string { return w.env[k] }, Out: &w.out, Err: &w.err,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
	inst := initInstance(t, s, p, "tester", root+"/home/tester")
	b := apply.New(context.Background(), s, p, false)
	b.ProbeProgram = "/opt/abox/bin/abox"
	writeTestFile(t, b.Store.File("github_token"), "sealed", 0o600)
	w.a = &AdminConfig{Ctx: context.Background(), S: s, P: p, Box: b, Inst: inst, Test: true, Admin: "tester",
		AdminHome: filepath.Join(root, "home", "tester"), Prompt: w.prompt}
	return w
}

func (w *adminWorld) config() string {
	data, _ := os.ReadFile(w.a.file())
	return string(data)
}

func TestDefaultConfigIsJqsSkeleton(t *testing.T) {
	data, err := DefaultConfig("tester", "", "", "", "")
	want := `{
  "schema_version": 4,
  "admin_user": "tester",
  "repos": [],
  "mentions": {
    "prefix": "/abox"
  },
  "limits": {
    "max_fix_loops": 2,
    "max_cost_per_run_usd": 2,
    "max_cost_per_day_usd": 15
  },
  "extensions": {}
}
`
	if err != nil || string(data) != want {
		t.Fatalf("%v\n%s", err, data)
	}
	// a skeleton with no model is a valid config (the box installs, warns and starts no work)
	if _, problems := box.CheckConfig("skeleton", data); problems != nil {
		t.Errorf("the skeleton does not validate: %q", problems)
	}
	// no harness: the models have no place, so the seed makes no extension for them
	data, _ = DefaultConfig("tester", `{"model":"a/b","providers":{"x":{}}}`, "c/d", "e/f", "")
	if strings.Contains(string(data), `"models"`) || strings.Contains(string(data), `"opencode"`) {
		t.Errorf("no harness: %s", data)
	}
	data, _ = DefaultConfig("tester", `{"model":"a/b","providers":{"x":{}}}`, "c/d", "e/f", "opencode")
	if !strings.Contains(string(data), `"providers": {
    "x": {}
  },`) || !strings.Contains(string(data), `"extensions": {
    "opencode": {
      "models": {
        "default": "c/d",
        "small": "e/f"
      }
    }
  }`) {
		t.Errorf("%s", data)
	}
	for _, seed := range []string{"[1]", "nope", `"x"`} {
		if _, err := DefaultConfig("tester", seed, "", "", ""); err == nil || err.Error() != "ABOX_SEED_CONFIG must be a JSON object" {
			t.Errorf("%s: %v", seed, err)
		}
	}
}

func TestTheSourceIsWrittenOnceAndNeverRewritten(t *testing.T) {
	w := newAdminWorld(t)
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(w.a.file()); info == nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v", info)
	}
	if info, _ := os.Stat(filepath.Dir(w.a.file())); info == nil || info.Mode().Perm() != 0o700 {
		t.Errorf("%v", info)
	}
	if !strings.Contains(w.out.String(), "   wrote "+w.a.file()+" (0600, no secrets)\n") {
		t.Errorf("%q", w.out.String())
	}
	writeTestFile(t, w.a.file(), "{\"edited\":true}\n", 0o644)
	if err := os.Chmod(w.a.file(), 0o644); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	if err := w.a.createSource(); err != nil || w.config() != "{\"edited\":true}\n" ||
		w.out.String() != "   admin config already exists: "+w.a.file()+"\n" {
		t.Errorf("%v %q %q", err, w.config(), w.out.String())
	}
	if info, _ := os.Stat(w.a.file()); info.Mode().Perm() != 0o600 {
		t.Errorf("%v", info.Mode())
	}
	w.a.AdminHome = ""
	if err := w.a.createSource(); err == nil || err.Error() != "cannot resolve the admin account" {
		t.Errorf("%v", err)
	}
}

// setRepos asks the repo host each new slug's default branch; the chassis runs no probe of its own.
func TestSetReposAsksTheRepoHostAndKeepsWhatIsThere(t *testing.T) {
	for _, auth := range []string{"token", "app"} {
		w := newAdminWorld(t)
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		host := &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "develop"}, {Slug: "o/r2", DefaultBranch: "trunk"}}}
		contracttest.BindRepoHost(t, w.root, host)
		if added, err := w.a.setRepos(w.a.file(), " o/r , ,o/r2\t"); err != nil || !added {
			t.Fatal(auth, added, err)
		}
		cfg := w.config()
		if !strings.Contains(cfg, `"slug": "o/r",
      "base": "develop",
      "setup": [],
      "test": [],
      "timeout_min": 60,
      "enabled": true`) || !strings.Contains(cfg, `"slug": "o/r2",
      "base": "trunk",`) {
			t.Errorf("%s: %s", auth, cfg)
		}
		if !strings.Contains(w.out.String(), "   repositories: o/r o/r2\n") {
			t.Errorf("%q", w.out.String())
		}
		for _, c := range w.run.Recorded() {
			if c.Cmd.Name == "systemd-run" {
				t.Errorf("a probe ran: %s", c.Cmd.Describe())
			}
		}
		before := strings.Replace(w.config(), `"base": "develop"`, `"base": "mine"`, 1)
		writeTestFile(t, w.a.file(), before, 0o600)
		if added, err := w.a.setRepos(w.a.file(), "o/r"); err != nil || added || !strings.Contains(w.config(), `"base": "mine"`) {
			t.Errorf("%v %v %s", added, err, w.config())
		}
	}
	w := newAdminWorld(t)
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	written := w.config()
	if _, err := w.a.setRepos(w.a.file(), "o/r,not a slug"); err == nil || err.Error() != "invalid repository slug: notaslug" {
		t.Errorf("%v", err)
	}
	if _, err := w.a.setRepos(w.a.file(), "o/r,a/b.git"); err == nil || err.Error() != "invalid repository slug: a/b.git" {
		t.Errorf("%v", err)
	}
	host := &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main"}},
		SlugErrors: map[string]contracttest.FakeError{"o/s": {Status: 401, Kind: "auth", Error: "bad credentials", Hint: "seal a valid token"}}}
	contracttest.BindRepoHost(t, w.root, host)
	if _, err := w.a.setRepos(w.a.file(), "o/r,o/s"); err == nil || err.Error() != "the repo host refused o/s (seal a valid token). No repository was added" {
		t.Errorf("%v", err)
	}
	if _, err := w.a.setRepos(w.a.file(), "o/r,o/none"); err == nil || !strings.Contains(err.Error(), "sees no such repository") {
		t.Errorf("%v", err)
	}
	for _, bad := range []string{"-c", "a..b", "a:b", "a b", "a\x01", "x@{1}", "a.lock", "a/", "/a", "a~1", "a^", "a\\b", "a*", ".a"} {
		w2 := newAdminWorld(t)
		if err := w2.a.createSource(); err != nil {
			t.Fatal(err)
		}
		contracttest.BindRepoHost(t, w2.root, &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: bad}}})
		if _, err := w2.a.setRepos(w2.a.file(), "o/r"); err == nil || !strings.Contains(err.Error(), "is not a branch name") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if w.config() != written {
		t.Errorf("a refused list changed the config:\n%s", w.config())
	}
}

// With no repo host to ask, the repositories are added with base main, said.
func TestSetReposWithNoRepoHostAddsBaseMain(t *testing.T) {
	for name, bind := range map[string]func(w *adminWorld){
		"none":   func(*adminWorld) {},
		"not up": func(w *adminWorld) { contracttest.DeadRepoHost(t, w.root) },
	} {
		w := newAdminWorld(t)
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		catalogIn(t, w.p)
		bind(w)
		if _, err := w.a.setRepos(w.a.file(), "o/r,o/s"); err != nil {
			t.Fatal(name, err)
		}
		if cfg := w.config(); strings.Count(cfg, `"base": "main"`) != 2 || !strings.Contains(w.out.String(), "not checked with the repo host") {
			t.Errorf("%s: %s %q", name, cfg, w.out.String())
		}
		// No repo host says the one wording, the catalog's repo hosts named (never ext add ID)
		if name == "none" && !strings.Contains(w.out.String(), "(This box has no repo host. Run sudo abox ext add github to add one)") {
			t.Errorf("none: %q", w.out.String())
		}
	}
}

func TestTheInstallerAsksNoRepositoryQuestion(t *testing.T) {
	w := newAdminWorld(t)
	w.prompt.Answers = []string{"o/r"}
	writeTestFile(t, w.a.file(), "{\"schema_version\":2,\"repos\":[]}\n", 0o600) // invalid: the run stops at validation
	err := w.a.Run()
	if len(w.prompt.Questions) != 0 {
		t.Errorf("asked %q", w.prompt.Questions)
	}
	if err == nil || err.Error() != "generated admin config is invalid" ||
		!strings.Contains(w.out.String(), "no repositories are configured, so the daemon stays paused. Add one with sudo abox repos add, then run sudo abox config sync") {
		t.Errorf("%v %q", err, w.out.String())
	}
}

func TestRepoCountIsJqsLength(t *testing.T) {
	w := newAdminWorld(t)
	for _, c := range []struct {
		doc  string
		n    int
		read bool
	}{
		{`{}`, 0, true}, {`{"repos":null}`, 0, true}, {`{"repos":false}`, 0, true}, {`{"repos":[]}`, 0, true},
		{`{"repos":[1,2]}`, 2, true}, {`{"repos":{"a":1}}`, 1, true}, {`{"repos":"ab"}`, 2, true}, {`{"repos":-3}`, 3, true},
		{`{"repos":true}`, 0, false}, {`[1]`, 0, false}, {`{`, 0, false}, {`null`, 0, true},
	} {
		writeTestFile(t, w.a.file(), c.doc, 0o600)
		if n, ok := w.a.repoCount(w.a.file()); n != c.n || ok != c.read {
			t.Errorf("%s: %d %v", c.doc, n, ok)
		}
	}
}

// A case-different slug is never replaced: the validator refuses the repeat, the install stops, the entry stays.
func TestSetReposNeverReplacesAnEntryThatDiffersInCase(t *testing.T) {
	w := newAdminWorld(t)
	writeTestFile(t, w.a.file(), `{"repos":[{"slug":"Acme/Widget","base":"develop","setup":["npm ci"]}]}`+"\n", 0o600)
	if _, err := w.a.setRepos(w.a.file(), "acme/widget"); err != nil {
		t.Fatal(err)
	}
	cfg := w.config()
	if !strings.Contains(cfg, `"slug": "Acme/Widget"`) || !strings.Contains(cfg, `"npm ci"`) || !strings.Contains(cfg, `"slug": "acme/widget"`) {
		t.Errorf("%s", cfg)
	}
	if _, lines := apply.CheckConfigFile(w.a.S.FS, w.a.file()); lines == nil {
		t.Errorf("the repeat validated")
	}
	w = newAdminWorld(t)
	writeTestFile(t, w.a.file(), `{"repos":[]}`+"\n", 0o600)
	if _, err := w.a.setRepos(w.a.file(), "a/b,A/B"); err != nil || strings.Count(w.config(), `"slug"`) != 2 {
		t.Errorf("%v %s", err, w.config())
	}
}

// Nothing converts an admin config of another schema: the install stops.
func TestAnAdminConfigOfAnotherSchemaIsRefused(t *testing.T) {
	w := newAdminWorld(t)
	const old = `{"schema_version":2,"admin_user":"tester","repos":[]}` + "\n"
	writeTestFile(t, w.a.file(), old, 0o600)
	w.a.NonInteractive = true
	if err := w.a.Run(); err == nil {
		t.Fatal("a schema 2 admin config was accepted")
	}
	if got := w.err.String(); !strings.Contains(got, "schema_version: must be 4") {
		t.Errorf("%q", got)
	}
}

func TestTheRepoEntryIsTheOneThatReposAdds(t *testing.T) {
	want := `{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":60,"enabled":true}` + "\n"
	if got := string(box.FormatCompact(repoEntry("o/r", "main"))); got != want {
		t.Errorf("the installer writes %s, want %s", got, want)
	}
	if got := string(box.FormatCompact(box.DefaultRepo("o/r", "main", nil))); got != want {
		t.Errorf("repos add writes %s, want %s", got, want)
	}
}

// An extensions/install.json naming no extension of the release stops the install before any question.
func TestTheInstallersChoicesComeFromInstallJSON(t *testing.T) {
	src := t.TempDir()
	if err := os.CopyFS(filepath.Join(src, "extensions"), os.DirFS(filepath.Join("..", "..", "..", "extensions"))); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, "extensions", "install.json"), `{"ghost": {"ask": "Enable the ghost?"}}`, 0o644)
	w := newAdminWorld(t)
	w.a.Box.Src = src
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	err := w.a.extensions(w.a.file())
	if err == nil || !strings.Contains(err.Error(), "install.json: ghost: not one of the release's extensions") || len(w.prompt.Questions) != 0 {
		t.Fatalf("%v %q", err, w.prompt.Questions)
	}
}

// Every install adds the default github extension, its options --option's only, and says its consent; a configuration
// that has it keeps it as it is.
func TestEveryInstallAddsTheDefaultExtensionWithItsConsent(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name        string
		interactive bool
		exts        []string
		opts        []GivenOption
		want        string
	}{
		{"non-interactive, no option", false, nil, nil, `{"github":{}}`},
		{"interactive, --option", true, nil, []GivenOption{{"github", "auth", "token"}}, `{"github":{"auth":"token"}}`},
		{"with --ext", false, []string{"mise"}, nil, `{"mise":{},"github":{}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newAdminWorld(t)
			w.a.Box.Src, w.a.NonInteractive, w.a.Exts, w.a.Options = src, !c.interactive, c.exts, c.opts
			if err := w.a.createSource(); err != nil {
				t.Fatal(err)
			}
			w.out.Reset()
			if err := w.a.extensions(w.a.file()); err != nil {
				t.Fatal(err)
			}
			doc, _ := box.ParseDoc([]byte(w.config()))
			if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions")))); got != c.want {
				t.Errorf("extensions %s, want %s", got, c.want)
			}
			for _, line := range []string{"   adds github (GitHub), with this consent:\n", "   Risk     elevated\n",
				"            the network for its service github\n", "            can start agent runs\n", "            holds code-host credentials\n"} {
				if !strings.Contains(w.out.String(), line) {
					t.Errorf("no %q in:\n%s", line, w.out.String())
				}
			}
			if len(w.prompt.Questions) != 0 {
				t.Errorf("asked %q", w.prompt.Questions)
			}
			kept := `{"schema_version": 4, "extensions": {"github": {"auth": "app", "x": 1}, "mise": {}}}` + "\n"
			writeTestFile(t, w.a.file(), kept, 0o600)
			w.out.Reset()
			if err := w.a.extensions(w.a.file()); err != nil || !strings.Contains(w.out.String(), "adds github (GitHub), with this consent") ||
				strings.Contains(w.out.String(), "extensions: ") || w.config() != kept {
				t.Errorf("%v %q:\n%s", err, w.out.String(), w.config())
			}
			// once the box has converged it, an install says nothing of it
			manifest := strings.Replace(w.read(w.p.Instance), `"schema_version": 1,`, `"schema_version": 1, "extensions": {"github":
  {"version": "1.0.0", "status": "installed", "v": 3, "origin": "abox"}},`, 1)
			writeTestFile(t, w.p.Instance, manifest, 0o644)
			w.out.Reset()
			if err := w.a.extensions(w.a.file()); err != nil || strings.Contains(w.out.String(), "added by default") || w.config() != kept {
				t.Errorf("%v %q:\n%s", err, w.out.String(), w.config())
			}
		})
	}
}

func (w *adminWorld) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

// A default is added once per box: once the admin removed it, no install adds it back.
func TestTheDefaultExtensionIsAddedOncePerBox(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := newAdminWorld(t)
	w.a.Box.Src, w.a.NonInteractive = src, true
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.config(), `"github"`) || !DefaultAdded(w.a.S.FS, w.p, "github") {
		t.Fatalf("a new box: the config\n%s\nthe manifest\n%s", w.config(), w.read(w.p.Instance))
	}
	removed := `{"schema_version": 4, "extensions": {}}` + "\n"
	for _, interactive := range []bool{false, true} {
		writeTestFile(t, w.a.file(), removed, 0o600)
		w.a.NonInteractive = !interactive
		w.out.Reset()
		if err := w.a.extensions(w.a.file()); err != nil || w.config() != removed || strings.Contains(w.out.String(), "github") {
			t.Errorf("after the removal (interactive %v): %v %q\n%s", interactive, err, w.out.String(), w.config())
		}
	}
	// a box whose configuration has it from before the record (or the update's conversion): kept, and recorded
	w2 := newAdminWorld(t)
	w2.a.Box.Src, w2.a.NonInteractive = src, true
	kept := `{"schema_version": 4, "extensions": {"github": {"auth": "app"}}}` + "\n"
	writeTestFile(t, w2.a.file(), kept, 0o600)
	if err := w2.a.extensions(w2.a.file()); err != nil || w2.config() != kept || !DefaultAdded(w2.a.S.FS, w2.p, "github") {
		t.Errorf("a configuration that has it: %v, recorded %v\n%s", err, DefaultAdded(w2.a.S.FS, w2.p, "github"), w2.config())
	}
}

// The install's harness is added as a default extension is; --harness none adds none.
func TestTheHarnessIsAddedAsADefaultOncePerBox(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	w := newAdminWorld(t)
	w.a.Box.Src, w.a.NonInteractive, w.a.Harness = src, true, "opencode"
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	doc, _ := box.ParseDoc([]byte(w.config()))
	if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions")))); got != `{"github":{},"opencode":{}}` ||
		!DefaultAdded(w.a.S.FS, w.p, "opencode") || !strings.Contains(w.out.String(), "adds opencode (OpenCode), with this consent") {
		t.Fatalf("extensions %s\n%s", got, w.out.String())
	}
	removed := `{"schema_version": 4, "extensions": {"github": {}}}` + "\n"
	writeTestFile(t, w.a.file(), removed, 0o600)
	if err := w.a.extensions(w.a.file()); err != nil || w.config() != removed {
		t.Errorf("after its removal: %v\n%s", err, w.config())
	}
	none := newAdminWorld(t)
	none.a.Box.Src, none.a.NonInteractive = src, true
	if err := none.a.createSource(); err != nil {
		t.Fatal(err)
	}
	err = none.a.extensions(none.a.file())
	noneDoc, _ := box.ParseDoc([]byte(none.config()))
	if err != nil || box.FieldOf(box.FieldOf(noneDoc, "extensions"), "opencode") != nil {
		t.Errorf("--harness none: %v\n%s", err, none.config())
	}
}

// --harness opencode,claude-code: both are added, the file names the first its default, and on a terminal
// the other is asked its model (an answer that is no model is asked again; an empty one leaves none); never asked
// without a terminal.
func TestTheHarnessesBesideTheDefaultAreAddedAndAskedTheirModel(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		answers        []string
		nonInteractive bool
		want           string
		asked          int
	}{
		{[]string{"nope", "anthropic/claude-sonnet-5-5"}, false, `{"models":{"default":"anthropic/claude-sonnet-5-5"}}`, 2},
		{[]string{""}, false, `{}`, 1},
		{nil, true, `{}`, 0},
	} {
		w := newAdminWorld(t)
		w.a.Box.Src, w.a.Harness, w.a.Others, w.a.Exts, w.a.NonInteractive = src, "opencode", []string{"claude-code"}, []string{"claude-code"}, c.nonInteractive
		w.prompt.Answers = c.answers
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		doc, _ := box.ParseDoc([]byte(w.config()))
		claude := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(doc, "extensions"), "claude-code"))))
		if box.FieldOf(doc, "harness") != "opencode" || box.FieldOf(box.FieldOf(doc, "extensions"), "opencode") == nil || claude != c.want ||
			len(w.prompt.Questions) != c.asked {
			t.Errorf("%v: claude-code %s, questions %q\n%s", c.answers, claude, w.prompt.Questions, w.config())
		}
		if c.asked > 0 && w.prompt.Questions[0] != "Claude's default model, provider/model (empty: none for now): " {
			t.Errorf("the question: %q", w.prompt.Questions[0])
		}
	}

	// the answer is checked on the added harness's own catalog: a model it does not have is asked again
	answer, err := box.ParseHarnessCatalog([]byte(`{"providers":[{"id":"anthropic","name":"Anthropic","key":{"env":["ANTHROPIC_API_KEY"],"sealed":false},"custom":false}],` +
		`"models":[{"provider":"anthropic","id":"claude-sonnet-5-5","name":"Sonnet","variants":[]}],"next":null}`))
	if err != nil {
		t.Fatal(err)
	}
	w := newAdminWorld(t)
	w.a.Box.Src, w.a.Harness, w.a.Others, w.a.Exts = src, "opencode", []string{"claude-code"}, []string{"claude-code"}
	asked := []string{}
	w.a.catalogOf = func(id string) box.Catalog { asked = append(asked, id); return answeredCatalog{answer} }
	w.prompt.Answers = []string{"anthropic/claude-nope", "anthropic/claude-sonnet-5-5"}
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	doc, _ := box.ParseDoc([]byte(w.config()))
	claude := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(doc, "extensions"), "claude-code"))))
	if claude != `{"models":{"default":"anthropic/claude-sonnet-5-5"}}` || len(w.prompt.Questions) != 2 || !slices.Contains(asked, "claude-code") ||
		slices.Contains(asked, "opencode") || !strings.Contains(w.out.String()+w.err.String(), "model claude-nope was not found for provider anthropic") {
		t.Errorf("claude-code %s, questions %q, catalogs %q: %s%s", claude, w.prompt.Questions, asked, w.out.String(), w.err.String())
	}

	// a model --option gave is not asked, and is checked on the same catalog: kept, and said when it lacks it
	w = newAdminWorld(t)
	w.a.Box.Src, w.a.Harness, w.a.Others, w.a.Exts = src, "opencode", []string{"claude-code"}, []string{"claude-code"}
	w.a.Options = []GivenOption{{ID: "claude-code", Key: "models.default", Value: "anthropic/claude-nope"}}
	w.a.catalogOf = func(string) box.Catalog { return answeredCatalog{answer} }
	if err := w.a.createSource(); err != nil {
		t.Fatal(err)
	}
	if err := w.a.extensions(w.a.file()); err != nil {
		t.Fatal(err)
	}
	doc, _ = box.ParseDoc([]byte(w.config()))
	claude = strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(doc, "extensions"), "claude-code"))))
	if claude != `{"models":{"default":"anthropic/claude-nope"}}` || len(w.prompt.Questions) != 0 ||
		!strings.Contains(w.out.String()+w.err.String(), "model claude-nope was not found for provider anthropic") {
		t.Errorf("--option: claude-code %s, questions %q: %s%s", claude, w.prompt.Questions, w.out.String(), w.err.String())
	}
	// the same with --non-interactive, or with no terminal to ask on: checked, said, kept
	for _, c := range []struct {
		name               string
		nonInteractive, tt bool
	}{{"--non-interactive", true, true}, {"no terminal", false, false}} {
		w = newAdminWorld(t)
		w.a.Box.Src, w.a.Harness, w.a.Others, w.a.Exts, w.a.NonInteractive = src, "opencode", []string{"claude-code"}, []string{"claude-code"}, c.nonInteractive
		if !c.tt {
			w.a.Prompt = nil
		}
		w.a.Options = []GivenOption{{ID: "claude-code", Key: "models.default", Value: "anthropic/claude-nope"}}
		w.a.catalogOf = func(string) box.Catalog { return answeredCatalog{answer} }
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		doc, _ = box.ParseDoc([]byte(w.config()))
		claude = strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(doc, "extensions"), "claude-code"))))
		if claude != `{"models":{"default":"anthropic/claude-nope"}}` || len(w.prompt.Questions) != 0 ||
			!strings.Contains(w.out.String()+w.err.String(), "model claude-nope was not found for provider anthropic") {
			t.Errorf("--option, %s: claude-code %s, questions %q: %s%s", c.name, claude, w.prompt.Questions, w.out.String(), w.err.String())
		}
	}
}

// --option on the install's own harness reaches the new configuration, with its models seeded (--model) or not; the
// option wins over the seed, and a kept configuration stays as it is.
func TestTheHarnesssOptionsReachTheConfiguration(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ model, want string }{
		{"", `{"models":{"small":"a/s","roles":{"triage":"a/t"}}}`},
		{"a/b", `{"models":{"default":"a/b","small":"a/s","roles":{"triage":"a/t"}}}`},
	} {
		w := newAdminWorld(t)
		w.a.Box.Src, w.a.NonInteractive, w.a.Harness, w.a.SeedModel = src, true, "opencode", c.model
		w.a.Options = []GivenOption{{"opencode", "models.small", "a/s"}, {"opencode", "models.roles.triage", "a/t"}}
		for range 2 { // the second: the file is there
			if err := w.a.createSource(); err != nil {
				t.Fatal(err)
			}
			if err := w.a.extensions(w.a.file()); err != nil {
				t.Fatal(err)
			}
			doc, _ := box.ParseDoc([]byte(w.config()))
			if got := strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(doc, "extensions"), "opencode")))); got != c.want {
				t.Errorf("--model %q: opencode %s, want %s", c.model, got, c.want)
			}
		}
	}
}

// answeredCatalog: a harness catalog that gives answer to every question.
type answeredCatalog struct{ answer *box.HarnessCatalog }

func (c answeredCatalog) Ask(box.CatalogQuery) (*box.HarnessCatalog, bool) { return c.answer, true }

// An install with --harness claude-code over a kept configuration whose default is OpenCode adds Claude and makes it the
// default, said; OpenCode stays. With no --harness, the install's harness is the kept one: nothing added.
func TestAnExplicitHarnessOverAKeptConfigurationIsTheDefault(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	kept := `{"schema_version": 4, "harness": "opencode", "extensions": {"github": {}, "opencode": {"models": {"default": "deepseek/deepseek-chat"}}}}` + "\n"
	for _, c := range []struct {
		harness, want string
		said          bool
	}{{"claude-code", "claude-code", true}, {"opencode", "opencode", false}} {
		w := newAdminWorld(t)
		w.a.Box.Src, w.a.NonInteractive, w.a.Harness = src, true, c.harness
		if err := os.MkdirAll(filepath.Dir(w.a.file()), 0o700); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, w.a.file(), kept, 0o600)
		if err := w.a.extensions(w.a.file()); err != nil {
			t.Fatal(err)
		}
		doc, _ := box.ParseDoc([]byte(w.config()))
		exts := box.FieldOf(doc, "extensions")
		said := strings.Contains(w.out.String(), "Runs that name no harness now use Claude. OpenCode, which the kept configuration named, stays installed")
		if box.FieldOf(doc, "harness") != c.want || box.FieldOf(exts, "opencode") == nil || box.FieldOf(exts, c.harness) == nil || said != c.said ||
			(c.harness == "opencode" && box.FieldOf(exts, "claude-code") != nil) {
			t.Errorf("--harness %s: harness %v, said %v\n%s\n%s", c.harness, box.FieldOf(doc, "harness"), said, w.config(), w.out.String())
		}
	}
}

// An install with --harness claude-code seeds claude-code's models, never OpenCode's.
func TestDefaultConfigSeedsTheInstallsHarness(t *testing.T) {
	data, err := DefaultConfig("tester", "", "anthropic/claude-sonnet-5-5", "", "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := box.ParseDoc(data)
	c := box.ConfigFrom(doc)
	if c.Harness != "claude-code" || c.Models.Default != "anthropic/claude-sonnet-5-5" || c.Extension("opencode") != nil {
		t.Fatalf("seeded: %s", data)
	}
}

// catalogIn links the repository's extensions into p's tree: the release catalog, whose providers the words name.
func catalogIn(t *testing.T, p box.Paths) {
	t.Helper()
	repo, err := filepath.Abs("../../../extensions")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, filepath.Join(p.Tree, "extensions")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
}

// The keys of the harnesses beside the default are asked once the file names their models, before the apply; one
// harness asks nothing more.
func TestTheKeysBesideTheDefaultAreAskedAfterTheirModels(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		others []string
		want   int
	}{{[]string{"claude-code"}, 1}, {nil, 0}} {
		w := newAdminWorld(t)
		w.a.Box.Src, w.a.Harness, w.a.Others, w.a.Exts, w.a.NoDefaults = src, "opencode", c.others, c.others, true
		w.prompt.Answers = []string{"anthropic/claude-sonnet-5-5"}
		asked := 0
		w.a.Keys = func(file string) error {
			asked++
			if cfg, ok := apply.ConfigAt(w.a.S.FS, file); !ok || cfg.ForHarness("claude-code").Models.Default != "anthropic/claude-sonnet-5-5" {
				t.Errorf("asked before the file names the model:\n%s", w.config())
			}
			return nil
		}
		if err := w.a.createSource(); err != nil {
			t.Fatal(err)
		}
		if err := w.a.extensionsAndKeys(w.a.file()); err != nil {
			t.Fatal(err)
		}
		if asked != c.want {
			t.Errorf("%q: asked %d times, want %d", c.others, asked, c.want)
		}
	}
}
