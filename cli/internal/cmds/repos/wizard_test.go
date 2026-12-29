package repos_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

func TestCandidatesListWhatTheCredentialSeesAndMarkTheManaged(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "acme/web", "--yes"); code != 0 {
		t.Fatalf("add: %s", errOut)
	}
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/web", DefaultBranch: "main", CanPush: true, Private: true},
			{Slug: "acme/api", DefaultBranch: "trunk", CanPush: true}, {Slug: "ACME/Web", DefaultBranch: "main"}, {Slug: "../x", DefaultBranch: "main"},
			{Slug: "acme/odd", DefaultBranch: "two words"}}
	})
	code, out, errOut := w.runAs("repos", "candidates", "--json")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	var got repos.Candidates
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if len(got.Repos) != 2 || got.Repos[0].Slug != "acme/api" || got.Repos[0].Managed || !got.Repos[1].Managed || !got.Repos[1].Private ||
		got.Truncated {
		t.Fatalf("%+v", got)
	}
	if asked := strings.Join(w.host.Seen(), " "); asked != "GET /repos" {
		t.Errorf("asked %s", asked)
	}
	if strings.Contains(out, `"notes"`) {
		t.Errorf("notes without any: %s", out)
	}
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/api", DefaultBranch: "trunk"}}
		f.Notes = []string{"installation 9 (bob): could not list its repositories: unavailable"}
		f.Truncated = true
	})
	code, out, errOut = w.runAs("repos", "candidates", "--json")
	got = repos.Candidates{}
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil {
		t.Fatalf("exit %d %v %s %s", code, err, out, errOut)
	}
	if len(got.Repos) != 1 || !got.Truncated || strings.Join(got.Notes, "|") != "installation 9 (bob): could not list its repositories: unavailable" {
		t.Errorf("%+v", got)
	}
	w.reset(nil)
	if code, out, _ := w.runAs("repos", "candidates"); code != 0 ||
		out != "note: installation 9 (bob): could not list its repositories: unavailable\nacme/api  trunk  public\n(only the first 500)\n" {
		t.Errorf("exit %d %q", code, out)
	}
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Errors = map[string]contracttest.FakeError{"/repos": {Kind: "auth", Error: "gh api user/repos failed: HTTP 401",
			Hint: "GitHub rejected the token. Run sudo abox github token to replace it."}}
	})
	if code, _, errOut := w.runAs("repos", "candidates"); code == 0 || errOut != "abox: GitHub rejected the token. Run sudo abox github token to replace it.\n" {
		t.Errorf("exit %d %q", code, errOut)
	}
	w.unbind()
	if code, _, errOut := w.runAs("repos", "candidates"); code == 0 || !strings.Contains(errOut, "This box has no repo host. Run sudo abox ext add ") || strings.Contains(errOut, "ext add ID") {
		t.Errorf("no repo host: exit %d %q", code, errOut)
	}
}

func webTree(root ...string) contracttest.FakeTree {
	t := contracttest.FakeTree{Files: map[string]string{"package.json": `{"scripts":{"test":"jest"}}`, "Makefile": "test:\n\tmake it\n"}}
	for _, name := range root {
		kind := "file"
		if name == "Makefile" {
			kind = "dir" // a folder of that name is no Makefile
		}
		t.Root = append(t.Root, contracttest.FakeEntry{Name: name, Type: kind})
	}
	return t
}

func TestInspectProposesTheRepositorysCommands(t *testing.T) {
	w := newWorld(t)
	w.hostAnswers(func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/web", DefaultBranch: "main"}}
		f.Trees = map[string]contracttest.FakeTree{"acme/web": webTree("package.json", "package-lock.json", ".nvmrc", "Makefile")}
	})
	code, out, errOut := w.runAs("repos", "inspect", "acme/web", "--json")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	var got struct {
		Slug       string `json:"slug"`
		Base       string `json:"default_branch"`
		Visibility string `json:"visibility"`
		Proposal   struct {
			Setup []string `json:"setup"`
			Test  []string `json:"test"`
			Pins  bool     `json:"pins"`
		} `json:"proposal"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got.Base != "main" || got.Visibility != "public" || strings.Join(got.Proposal.Setup, "|") != "npm ci" ||
		strings.Join(got.Proposal.Test, "|") != "npm test" || !got.Proposal.Pins {
		t.Fatalf("%+v", got)
	}
	if asked := strings.Join(w.host.Seen(), " "); asked != "GET /repo?slug=acme%2Fweb GET /repo/files?names=package.json&names=Makefile&names=pyproject.toml&slug=acme%2Fweb" {
		t.Errorf("asked %s", asked)
	}
	if code, _, _ := w.runAs("repos", "inspect", "../x"); code != 2 {
		t.Errorf("a slug that is not one: exit %d", code)
	}
	// the hint names the box's extension that prepares repositories (repo.prepare) when no installed one does
	if err := os.CopyFS(filepath.Join(w.root, "opt", "abox", "extensions", "mise"), os.DirFS(filepath.Join("..", "..", "..", "..", "extensions", "mise"))); err != nil {
		t.Fatal(err)
	}
	nvmrc := func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/web", DefaultBranch: "main"}}
		f.Trees = map[string]contracttest.FakeTree{"acme/web": webTree(".nvmrc")}
	}
	w.hostAnswers(nvmrc)
	if code, out, _ := w.runAs("repos", "inspect", "acme/web"); code != 0 || !strings.Contains(out, "runtimes: pinned. The mise extension installs them. Run sudo abox ext add mise to add it") {
		t.Errorf("no hint without an extension that prepares: exit %d %q", code, out)
	}
	w.hostAnswers(nvmrc)
	if code, out, _ := w.runAs("repos", "inspect", "acme/web", "--json"); code != 0 || !strings.Contains(out, `"preparer":"mise"`) {
		t.Errorf("exit %d %s", code, out)
	}
	instance := filepath.Join(w.root, "etc", "abox", "instance.json")
	manifest, _ := os.ReadFile(instance)
	for name, record := range map[string]map[string]any{
		// the catalog's manifest says it prepares
		"mise installed": {"mise": map[string]any{"v": 3, "origin": "abox", "version": "1.0.0", "status": "installed"}},
		// another id, whose recorded manifest prepares: the rule, not the name
		"another preparer": {"rt": map[string]any{"v": 3, "origin": "outside", "version": "1.0.0", "status": "installed",
			"manifest": map[string]any{"id": "rt", "version": "1.0.0", "name": "rt", "description": "runtimes", "repo": map[string]any{"prepare": []string{"rt install"}}}}},
	} {
		doc := map[string]any{}
		_ = json.Unmarshal(manifest, &doc)
		doc["extensions"] = record
		data, _ := json.Marshal(doc)
		w.write(instance, data, 0o644)
		w.hostAnswers(nvmrc)
		if code, out, _ := w.runAs("repos", "inspect", "acme/web"); code != 0 || strings.Contains(out, "runtimes: pinned") {
			t.Errorf("%s: a hint: exit %d %q", name, code, out)
		}
		w.hostAnswers(nvmrc)
		if code, out, _ := w.runAs("repos", "inspect", "acme/web", "--json"); code != 0 || strings.Contains(out, "preparer") {
			t.Errorf("%s: exit %d %s", name, code, out)
		}
	}
	w.write(instance, manifest, 0o644)
	// a repository with no commit: no tree
	empty := func(f *contracttest.RepoHostFake) {
		f.Repos = []contracttest.FakeRepo{{Slug: "acme/new", DefaultBranch: "main", Private: true}}
	}
	w.hostAnswers(empty)
	if code, out, _ := w.runAs("repos", "inspect", "acme/new"); code != 0 || out != "acme/new  default branch main  private\n  empty: no commits yet, nothing to propose\n" {
		t.Errorf("exit %d %q", code, out)
	}
	w.hostAnswers(empty)
	if code, out, _ := w.runAs("repos", "inspect", "acme/new", "--json"); code != 0 || !strings.Contains(out, `"empty":true`) {
		t.Errorf("exit %d %s", code, out)
	}
	// one the repo host has not
	w.reset(nil)
	w.unbind()
	contracttest.BindRepoHost(t, w.root, &contracttest.RepoHostFake{})
	if code, _, errOut := w.runAs("repos", "inspect", "acme/gone"); code == 0 || errOut != "abox: the repo host returned nothing about acme/gone\n" {
		t.Errorf("exists false: exit %d %q", code, errOut)
	}
}

// Scripted form on the box, no --yes and no terminal: nothing is written, the --yes command named (env file values
// never in it, nor in any output); --setting is refused.
func TestTheScriptedFormOnTheBox(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(t.TempDir(), "app.env")
	w.write(file, []byte("APP_MODE=staging-box\nOTHER=x\n"), 0o600)
	w.reset(nil)
	before := mustRead(t, w.src)
	code, out, errOut := w.runAs("repos", "add", "acme/web", "--test", "make test", "--env-file", file, "--plain", "APP_MODE")
	if code != 1 || !strings.Contains(errOut, "abox: Not applied, because there is no terminal to ask. Run sudo abox repos add acme/web "+
		"--test 'make test' --env-file "+file+" --plain APP_MODE --yes to apply it.\n") || strings.Contains(out+errOut, "staging-box") ||
		strings.Contains(out+errOut, "config sync") {
		t.Errorf("exit %d out %q err %q", code, out, errOut)
	}
	if mustRead(t, w.src) != before {
		t.Error("the entry was written")
	}
	if _, err := os.Stat(filepath.Join(w.root, "etc", "abox", "repo-env", "acme__web.env")); err == nil {
		t.Error("a value was written")
	}
	for _, c := range w.h.Runner.Recorded() {
		if strings.HasSuffix(c.Cmd.Name, "/abox") {
			t.Errorf("a process was run for the values: %s", c.Cmd.Describe())
		}
	}
	if code, _, errOut := w.run("repos", "add", "acme/api", "--setting", "docker.compose=dev.yml"); code != 2 ||
		!strings.Contains(errOut, "unknown option: --setting") || mustRead(t, w.src) != before {
		t.Errorf("--setting: exit %d %s", code, errOut)
	}
}
