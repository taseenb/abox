package repos_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
)

func registry() *cli.Registry {
	reg := cli.NewRegistry()
	repos.Register(reg, nil)
	return reg
}

type world struct {
	t          *testing.T
	root       string
	home       string
	src        string
	good       []byte
	h          *clitest.Harness
	visibility map[string]string
	// host: the box's repo host, served through anyRepo; asked hears each repository asked of first
	host  *contracttest.RepoHostFake
	asked func(slug string)
}

// anyRepo serves w.host knowing every repository asked of, except those SlugErrors answers.
type anyRepo struct{ w *world }

func (a anyRepo) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	w, f := a.w, a.w.host
	if slug := r.URL.Query().Get("slug"); slug != "" {
		if w.asked != nil {
			w.asked(slug)
		}
		_, refused := f.SlugErrors[slug]
		if !refused && !slices.ContainsFunc(f.Repos, func(x contracttest.FakeRepo) bool { return x.Slug == slug }) {
			base := "main"
			if slug == "o/t" {
				base = "trunk"
			}
			f.Repos = append(f.Repos, contracttest.FakeRepo{Slug: slug, DefaultBranch: base, CanPush: true, Private: w.visibility[slug] == "private"})
		}
	}
	f.ServeHTTP(rw, r)
}

// hostTitle: the bound host as a refusal names it: its manifest's name, else (here: no catalog names it) its id.
const hostTitle = "forge"

func newHost() *contracttest.RepoHostFake {
	return &contracttest.RepoHostFake{SlugErrors: map[string]contracttest.FakeError{
		"o/refused": {Kind: "refused", Error: "gh api repos/o/refused failed: HTTP 403"}}}
}

func (w *world) bind() { w.t.Helper(); contracttest.BindRepoHost(w.t, w.root, anyRepo{w}) }

func (w *world) unbind() {
	w.t.Helper()
	if err := os.RemoveAll(filepath.Join(w.root, "run", "abox-svc", "repo-host-1")); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) hostAnswers(set func(f *contracttest.RepoHostFake)) {
	w.t.Helper()
	w.reset(nil)
	w.host = newHost()
	set(w.host)
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	w := &world{t: t, root: root, home: filepath.Join(root, "home", "tester")}
	w.src = filepath.Join(w.home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.good = []byte(strings.ReplaceAll(string(data), "<ROOT>", root))
	w.write(w.src, w.good, 0o600)
	w.write(filepath.Join(root, "etc", "abox", "config.json"), w.good, 0o644)
	w.write(filepath.Join(root, "etc", "credstore.encrypted", "abox-provider-deepseek.cred"), []byte("sealed"), 0o600)
	w.write(filepath.Join(root, "etc", "credstore.encrypted", "abox-github-token.cred"), []byte("sealed"), 0o600)
	// repos add keeps the host's visibility answer in the state folder
	w.write(filepath.Join(root, "var", "lib", "abox", ".keep"), nil, 0o644)
	fakeApply(t, func(context.Context, *apply.Box, string) error { return nil }) // the apply is a fake
	w.host = newHost()
	w.bind()
	w.reset(map[string]string{})
	return w
}

// applied: the apply's step line before a change's summary
const applied = "✓ Applied · nothing to restart\n"

// catalog: the box's tree holds the shipped catalog, which a set's or a remove's plan reads.
func (w *world) catalog() {
	w.t.Helper()
	shipped, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "extensions"))
	if err != nil {
		w.t.Fatal(err)
	}
	tree := filepath.Join(w.root, "opt", "abox", "extensions")
	if err := os.RemoveAll(tree); err != nil {
		w.t.Fatal(err)
	}
	if err := os.CopyFS(tree, os.DirFS(shipped)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) reset(vars map[string]string) {
	env := map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester"}
	for k, v := range vars {
		env[k] = v
	}
	w.h = clitest.New(env)
	r := w.h.Runner
	r.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + w.home + ":/bin/bash\n")
	r.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	r.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		w.t.Errorf("a probe ran (GitHub is the repo host's): %s", c.Describe())
		return sys.Result{ExitCode: 1}
	})
}

// terminal: the next runAs's standard input and error are a terminal's, typed the keys.
func (w *world) terminal(keys string) {
	w.t.Helper()
	w.reset(nil)
	onTerminal(w.h, keys)
}

func (w *world) write(path string, data []byte, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	w.reset(nil)
	return w.runAs(args...)
}

func (w *world) runAs(args ...string) (int, string, string) {
	w.t.Helper()
	code := w.h.Run(registry(), args...)
	return code, strings.ReplaceAll(w.h.Out.String(), w.root, "<ROOT>"), strings.ReplaceAll(w.h.Err.String(), w.root, "<ROOT>")
}

func (w *world) file() (string, string) {
	w.t.Helper()
	info, err := os.Stat(w.src)
	if err != nil {
		w.t.Fatal(err)
	}
	return fmt.Sprintf("%o", info.Mode().Perm()), strings.ReplaceAll(mustRead(w.t, w.src), w.root, "<ROOT>")
}

func (w *world) check(golden string, args ...string) {
	w.t.Helper()
	code, out, errOut := w.run(args...)
	perm, data := "", ""
	if _, err := os.Stat(w.src); err == nil {
		perm, data = w.file()
	}
	clitest.CheckBoxCase(w.t, golden, clitest.BoxCase{Exit: code, Stdout: out, FileMode: perm, Sections: map[string]string{"file": data},
		Stderr: notRendered.ReplaceAllString(errOut, "")}) // a plan renders the harness's files: no node here
}

var notRendered = regexp.MustCompile(`(?m)^abox: warning: the harness's configuration would not render: .*\n`)

func TestReposReplaysTheRecordedSession(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.check("repos/list-empty", "repos", "list")
	w.check("repos/add-probed", "repos", "add", "o/r", "--yes")
	w.check("repos/add-probed-trunk", "repos", "add", "o/t", "--yes")
	w.check("repos/add-base-setup", "repos", "add", "o/s", "--base", "dev", "--setup", "npm ci", "--setup", "make test", "--yes")
	w.check("repos/list-three", "repos", "list")
	w.check("repos/add-replace", "repos", "add", "o/r", "--base", "other", "--yes")
	if code, _, _ := w.run("repos", "add", "o/n", "--setup", "a\nb", "--setup", "", "--yes"); code != 0 {
		t.Fatalf("setup with a line feed: exit %d", code)
	}
	if _, data := w.file(); !strings.Contains(data, `"setup": [`+"\n"+`        "a\nb"`+"\n"+`      ],`) {
		t.Errorf("the setup command was not kept whole:\n%s", data)
	}
	w.check("repos/remove", "repos", "remove", "o/n", "--yes")
	w.check("repos/remove-absent", "repos", "remove", "o/none")
	before := mustRead(t, w.src)
	if code, out, errOut := w.run("repos", "add", "../.."); code != 2 || out != "" ||
		!strings.HasPrefix(errOut, "abox: ../.. is not a valid repository name. Write it as OWNER/REPO\n") || mustRead(t, w.src) != before {
		t.Errorf("../..: exit %d %q %q", code, out, errOut)
	}
	for _, slug := range []string{"-o/r", "o/r.git", "o_x/r"} {
		if code, _, _ := w.run("repos", "add", slug); code != 2 {
			t.Errorf("%s: exit %d", slug, code)
		}
	}
	// the repo host's refusal says why; no probe unit's stderr
	w.check("repos/add-refused", "repos", "add", "o/refused")
	w.write(w.src, []byte(strings.Replace(mustRead(t, w.src), "\n}\n", ",\n  \"typo\": 1\n}\n", 1)), 0o600)
	w.check("repos/add-invalid-edit", "repos", "add", "o/x")
	w.check("repos/remove-invalid-edit", "repos", "remove", "o/r", "--yes")
	w.write(w.src, w.good, 0o640)
	w.check("repos/add-mode", "repos", "add", "o/m", "--base", "main", "--yes")
	w.write(w.src, w.good, 0o600)
	// no repo host bound: added, its base a guess, said
	w.unbind()
	w.check("repos/add-no-token", "repos", "add", "o/q", "--yes")
	out := clitest.LoadBoxCase(t, "repos/add-no-token").Stdout
	// its warning fits a 100-column terminal from a client too (`abox -b BOX ` for `sudo abox `)
	if note, _, _ := strings.Cut(out, "\n"); len([]rune(strings.Replace(note, "sudo abox ", "abox -b a-long-box ", 1))) > 100 {
		t.Errorf("the note is %d columns: %q", len([]rune(note)), note)
	}
	w.bind()
	w.write(w.src, w.good, 0o600)
	if err := os.Remove(w.src); err != nil {
		t.Fatal(err)
	}
	w.check("repos/list-missing", "repos", "list")
	w.check("repos/add-missing", "repos", "add", "o/z")
	w.check("repos/remove-missing", "repos", "remove", "o/z")
	w.write(w.src, w.good, 0o600)
	w.write(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(strings.Replace(string(w.good), `"default": "deepseek/deepseek-flash"`, `"default": "nokey/m"`, 1)), 0o644)
	w.check("repos/list-nokey-warning", "repos", "list")
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// repos add asks the repo host (the core's cli binding) about the one repository: no probe unit, no chassis credential.
func TestReposAddAsksTheRepoHost(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	// Asked before the plan, for its files (the commands not given), then at the plan and at the apply
	ask := "GET /repo?slug=o%2Fr GET /repo/access?change=1&slug=o%2Fr "
	if got := strings.Join(w.host.Seen(), " "); got != ask+"GET /repo?slug=o%2Fr GET /repo/files?names=package.json&names=Makefile&names=pyproject.toml&slug=o%2Fr "+ask+strings.TrimSpace(ask) {
		t.Errorf("asked: %s", got)
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.Contains(c, "github_token") || strings.HasPrefix(c, "systemd-run") {
			t.Errorf("the chassis probed GitHub: %s", c)
		}
	}
}

// A repository the host lacks (or names no branch of), or cannot be asked about, is refused; nothing changes.
func TestARepositoryTheRepoHostDoesNotHaveIsRefused(t *testing.T) {
	w := newWorld(t)
	w.host.Repos = append(w.host.Repos, contracttest.FakeRepo{Slug: "o/nobranch"})
	mode, before := w.file()
	if code, _, errOut := w.run("repos", "add", "o/nobranch"); code == 0 || errOut != "abox: the repo host named no default branch for o/nobranch, so nothing was changed\n" {
		t.Errorf("no branch: exit %d %q", code, errOut)
	}
	w.unbind()
	contracttest.BindRepoHost(t, w.root, &contracttest.RepoHostFake{})
	if code, _, errOut := w.run("repos", "add", "o/missing"); code == 0 ||
		errOut != "abox: the repo host refused o/missing, because the box's credential sees no such repository. Nothing was changed\n" {
		t.Errorf("exists false: exit %d %q", code, errOut)
	}
	contracttest.DeadRepoHost(t, w.root)
	if code, _, errOut := w.run("repos", "add", "o/r"); code == 0 || !strings.HasPrefix(errOut, "abox: could not ask the repo host about o/r (repo-host@1 repo: no answer on ") ||
		!strings.HasSuffix(errOut, "), so nothing was changed\n") {
		t.Errorf("no answer: exit %d %q", code, errOut)
	}
	if afterMode, after := w.file(); afterMode != mode || after != before {
		t.Error("a refused add changed the admin's file")
	}
}

// A repository the box cannot push to is refused before anything changes: who the credential acts as, then the
// host's fix; a host without the access read is asked repo's can_push.
func TestARepositoryTheBoxCannotPushToIsRefused(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.host.Repos = append(w.host.Repos, contracttest.FakeRepo{Slug: "o/ro", DefaultBranch: "main"})
	mode, before := w.file()
	code, _, errOut := w.run("repos", "add", "o/ro")
	want := "abox: " + hostTitle + " refused o/ro. The box's token acts as abox-test-bot, and abox-test-bot cannot push to o/ro. " +
		"Give abox-test-bot write access to o/ro. Nothing was changed\n"
	if code == 0 || errOut != want {
		t.Errorf("read-only: exit %d %q\nwant %q", code, errOut, want)
	}
	// the App: its bot, and the install link as the fix
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	w.host.Access = map[string]contracttest.FakeAccess{"o/ro": {Push: contracttest.FakeVerdict{Why: "Install the GitHub App on o/ro at https://github.com/apps/abox-test/installations/new."},
		Credential: "The box's " + hostTitle + " App"}}
	code, _, errOut = w.run("repos", "add", "o/ro")
	want = "abox: " + hostTitle + " refused o/ro. The box's " + hostTitle + " App acts as abox-test[bot], and abox-test[bot] cannot push to o/ro. " +
		"Install the GitHub App on o/ro at https://github.com/apps/abox-test/installations/new. Nothing was changed\n"
	if code == 0 || errOut != want {
		t.Errorf("the App: exit %d %q\nwant %q", code, errOut, want)
	}
	// a host without the read (404): repo's can_push decides
	w.host.Access, w.host.NoAccess = nil, true
	code, _, errOut = w.run("repos", "add", "o/ro")
	if want := "abox: " + hostTitle + " refused o/ro. The box's credential cannot push to o/ro. Nothing was changed\n"; code == 0 || errOut != want {
		t.Errorf("no access read: exit %d %q", code, errOut)
	}
	// the read's transient answer: as for a host that cannot be asked
	w.host.NoAccess = false
	w.host.Errors = map[string]contracttest.FakeError{"/repo/access": {Kind: "transient", Error: "GitHub did not answer the push check of o/ro"}}
	code, _, errOut = w.run("repos", "add", "o/ro")
	if want := "abox: could not ask the repo host about o/ro (GitHub did not answer the push check of o/ro), so nothing was changed\n"; code == 0 || errOut != want {
		t.Errorf("transient: exit %d %q", code, errOut)
	}
	// the access read refused (repo answered): the host's refusal, not a host that could not be asked
	w.host.Errors = map[string]contracttest.FakeError{"/repo/access": {Kind: "refused", Error: "GitHub refused the push check of o/ro"}}
	code, _, errOut = w.run("repos", "add", "o/ro")
	if want := "abox: the repo host refused o/ro (GitHub refused the push check of o/ro), so nothing was changed\n"; code == 0 || errOut != want {
		t.Errorf("refused: exit %d %q", code, errOut)
	}
	// no credential sealed: the repo's refusal (the read is not asked)
	w.host.Errors = nil
	w.host.SlugErrors["o/ro"] = contracttest.FakeError{Kind: "auth", Error: "no GitHub credential is sealed"}
	code, _, errOut = w.run("repos", "add", "o/ro")
	if want := "abox: the repo host refused o/ro (no GitHub credential is sealed), so nothing was changed\n"; code == 0 || errOut != want {
		t.Errorf("no credential: exit %d %q", code, errOut)
	}
	if afterMode, after := w.file(); afterMode != mode || after != before {
		t.Error("a refused add changed the admin's file")
	}
	// the host without the read, and a repository it can push to: added
	delete(w.host.SlugErrors, "o/ro")
	w.host.NoAccess = true
	if code, out, errOut := w.run("repos", "add", "o/ok", "--yes"); code != 0 || !strings.Contains(out, "added o/ok (base main)") {
		t.Errorf("can_push fallback: exit %d %q %q", code, out, errOut)
	}
}

func TestAsTheAdminReposAddAsksNoOne(t *testing.T) {
	w := newWorld(t)
	w.reset(map[string]string{"ABOX_TEST": ""})
	before := mustRead(t, w.src)
	// The add plans and applies through repos.add, root's (it edited the admin's file and said config sync)
	code, out, errOut := w.runAs("repos", "add", "o/r")
	if code != 1 || out != "" || errOut != "abox: this needs root. Run it with sudo abox repos add\n" {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if asked := w.host.Seen(); len(asked) != 0 {
		t.Errorf("GitHub was asked as the admin: %q", asked)
	}
	if mustRead(t, w.src) != before {
		t.Error("the admin's file changed")
	}
}

func TestAsRootTheFileStaysTheAdmins(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to own a file as someone else")
	}
	w := newWorld(t)
	dir := filepath.Dir(w.src)
	if err := os.Chown(dir, 1000, 1000); err != nil {
		t.Fatal(err)
	}
	w.reset(map[string]string{"ABOX_TEST": ""})
	w.h.Env.IsRoot = func() bool { return true }
	if code, _, errOut := w.runAs("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	info, err := os.Stat(w.src)
	if err != nil {
		t.Fatal(err)
	}
	if uid, gid, _ := sys.FileOwner(info); uid != 1000 || gid != 1000 || info.Mode().Perm() != 0o600 {
		t.Errorf("owner %d:%d mode %v", uid, gid, info.Mode().Perm())
	}
}

func TestReposRefusals(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"repos", "remove"}, {"repos", "add", "not-a-slug"}, {"repos", "add"}, {"repos", "add", "o/a", "o/b"},
		{"repos", "add", "o/a", "--bogus"}} {
		before := mustRead(t, w.src)
		w.reset(map[string]string{"ABOX_NON_INTERACTIVE": "1"})
		if code, out, errOut := w.runAs(args...); code != 2 || out != "" || !strings.Contains(errOut, "usage: abox repos") || mustRead(t, w.src) != before {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
	if code, _, errOut := w.run("repos", "add", "not-a-slug"); code != 2 || !strings.HasPrefix(errOut, "abox: not-a-slug is not a valid repository name. Write it as OWNER/REPO\n") {
		t.Errorf("the slug's words: %q", errOut)
	}
}

func TestReposJSON(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.run("repos", "add", "o/r", "--yes")
	for _, c := range []struct{ args, want string }{
		{"repos list --json", `{"repos":["o/r"],"entries":[{"repo":"o/r","base":"main","enabled":true}]}`},
		{"repos remove o/r --json --yes", `{"slug":"o/r"}`},
		{"repos list --json", `{"repos":[],"entries":[]}`},
		{"repos list", ""},
	} {
		code, out, _ := w.run(strings.Fields(c.args)...)
		if code != 0 || strings.TrimSuffix(out, "\n") != c.want {
			t.Errorf("%s: exit %d %q", c.args, code, out)
		}
		if c.want != "" {
			var v any
			if json.Unmarshal([]byte(out), &v) != nil {
				t.Errorf("%s: not JSON: %q", c.args, out)
			}
		}
	}
}

// ownerFS records the writes of one file (the admin's: the visibility cache is written too)
type ownerFS struct {
	sys.FS
	path     string
	uid, gid int
	calls    int
}

func (f *ownerFS) WriteFileAs(path string, data []byte, mode os.FileMode, uid, gid int) error {
	if path == f.path {
		f.uid, f.gid, f.calls = uid, gid, f.calls+1
	}
	return f.FS.WriteFileAs(path, data, mode, -1, -1)
}

func TestTheWriteAsksForTheOwnerOfTheAdminsDirectory(t *testing.T) {
	for _, root := range []bool{true, false} {
		w := newWorld(t)
		w.reset(map[string]string{})
		fs := &ownerFS{FS: sys.OSFS{NoSync: true}, path: w.src}
		w.h.Env.FS = fs
		w.h.Env.IsRoot = func() bool { return root }
		if code, _, errOut := w.runAs("repos", "add", "o/r", "--edit-only"); code != 0 || fs.calls != 1 {
			t.Fatalf("root=%v: exit %d %s, %d writes", root, code, errOut, fs.calls)
		}
		info, err := os.Stat(filepath.Dir(w.src))
		if err != nil {
			t.Fatal(err)
		}
		uid, gid, _ := sys.FileOwner(info)
		wantUID, wantGID := -1, -1
		if root && uid != 0 {
			wantUID, wantGID = uid, gid
		}
		if fs.uid != wantUID || fs.gid != wantGID {
			t.Errorf("root=%v: the write asked for %d:%d, want %d:%d", root, fs.uid, fs.gid, wantUID, wantGID)
		}
	}
}

// repos add reads the admin's file after the host answers: an edit made meanwhile is kept.
func TestReposAddReadsTheFileAfterTheProbe(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.asked = func(string) {
		edited := strings.Replace(string(w.good), `"repos": [],`, `"repos": [{"slug": "o/edited", "base": "main"}],`, 1)
		if err := os.WriteFile(w.src, []byte(edited), 0o600); err != nil {
			t.Error(err)
		}
	}
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	if got := mustRead(t, w.src); !strings.Contains(got, `"o/edited"`) || !strings.Contains(got, `"o/r"`) {
		t.Errorf("the edit made while GitHub was asked was lost:\n%s", got)
	}
}

// Names ignore case: add replaces an entry spelled otherwise and remove finds it.
func TestReposAddAndRemoveIgnoreTheCaseOfASlug(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("add o/r: exit %d %s", code, errOut)
	}
	if code, _, errOut := w.run("repos", "add", "O/R", "--base", "dev", "--yes"); code != 0 {
		t.Fatalf("add O/R: exit %d %s", code, errOut)
	}
	if code, out, _ := w.run("repos", "list"); code != 0 || out != "REPO  PROJECT  BASE  ENABLED\nO/R   -        dev   yes\n" {
		t.Errorf("after add O/R: %q", out)
	}
	if code, _, errOut := w.run("repos", "remove", "o/r", "--yes"); code != 0 {
		t.Fatalf("remove o/r: exit %d %s", code, errOut)
	}
	if code, out, _ := w.run("repos", "list"); code != 0 || out != "" {
		t.Errorf("after remove o/r: %q", out)
	}
}

func TestReposAddInGitHubAppMode(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	w.host.Repos = []contracttest.FakeRepo{{Slug: "o/site", DefaultBranch: "trunk", CanPush: true}}
	refusal := "the GitHub App is not installed on o/missing: https://github.com/apps/abox-test/installations/new"
	w.host.SlugErrors["o/missing"] = contracttest.FakeError{Kind: "refused", Error: refusal}
	code, out, errOut := w.run("repos", "add", "o/site", "--yes")
	if code != 0 || !strings.Contains(out, "added o/site (base trunk)") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	mode, before := w.file()
	code, _, errOut = w.run("repos", "add", "o/missing")
	// the refusal is in the error: the web's wizard reads only the error
	if code == 0 || errOut != "abox: the repo host refused o/missing ("+refusal+"), so nothing was changed\n" {
		t.Fatalf("not installed: exit %d %q", code, errOut)
	}
	if afterMode, after := w.file(); afterMode != mode || after != before {
		t.Error("a refused add changed the admin's file")
	}
}

func TestReposAddWarnsOfPublicAndPrivate(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	w.write(filepath.Join(w.root, "var", "lib", "abox", ".keep"), nil, 0o644)
	w.visibility = map[string]string{"o/pub": "public", "o/priv": "private"}
	if code, _, errOut := w.run("repos", "add", "o/pub", "--yes"); code != 0 || notRendered.ReplaceAllString(errOut, "") != "" {
		t.Fatalf("public: exit %d %q", code, errOut)
	}
	code, out, errOut := w.run("repos", "add", "o/priv", "--json", "--yes")
	want := "abox: warning: this box watches public and private repositories: text in a public repository's issues can steer the agents " +
		"into the private ones' code and values. One trust domain per box (https://abox.my/docs/security/what-you-should-do/). Public: o/pub; private: o/priv.\n"
	if code != 0 || notRendered.ReplaceAllString(errOut, "") != want || out != `{"slug":"o/priv","base":"main","probed":true,"visibility":"private"}`+"\n" {
		t.Errorf("private: exit %d %q %q", code, out, errOut)
	}
	data, err := os.ReadFile(filepath.Join(w.root, "var", "lib", "abox", "repo-visibility.json"))
	if err != nil || !strings.Contains(string(data), `"o/priv": {`) || !strings.Contains(string(data), `"o/pub": {`) {
		t.Errorf("cache %v:\n%s", err, data)
	}
}

// --harness names the harness a repository's runs start on: an alias is written as its id, ” takes it away; a harness
// the configuration does not hold is refused naming its ext add, a word that names none is a usage error.
func TestReposSetHarness(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	if code, _, errOut := w.run("repos", "set", "o/r", "--harness", "claude-code", "--yes"); code != 1 ||
		!strings.Contains(errOut, "claude-code is not installed. Run sudo abox ext add claude-code first.") {
		t.Errorf("not installed: exit %d %q", code, errOut)
	}
	if code, _, errOut := w.run("repos", "set", "o/r", "--harness", "nope", "--yes"); code != 2 ||
		!strings.Contains(errOut, "--harness takes a harness's id or alias") {
		t.Errorf("no harness: exit %d %q", code, errOut)
	}
	both := strings.Replace(mustRead(t, w.src), `"extensions": {`,
		`"extensions": {"claude-code": {"models": {"default": "deepseek/deepseek-flash"}}, `, 1)
	w.write(w.src, []byte(both), 0o600)
	w.write(filepath.Join(w.root, "etc", "abox", "config.json"), []byte(both), 0o644)
	if code, out, errOut := w.run("repos", "set", "o/r", "--harness", "claude", "--yes"); code != 0 ||
		out != applied+"updated o/r (harness)\n" || !strings.Contains(mustRead(t, w.src), `"harness": "claude-code"`) {
		t.Fatalf("by its alias: exit %d %q %q", code, out, errOut)
	}
	if code, out, _ := w.run("repos", "list"); code != 0 || !strings.Contains(out, "HARNESS") || !strings.Contains(out, "claude-code") {
		t.Errorf("list: exit %d %q", code, out)
	}
	if code, out, errOut := w.run("repos", "set", "o/r", "--harness", "", "--json", "--yes"); code != 0 ||
		out != `{"slug":"o/r","fields":["harness"]}`+"\n" || strings.Contains(mustRead(t, w.src), `"harness"`) {
		t.Errorf("'': exit %d %q %q", code, out, errOut)
	}
	if code, out, _ := w.run("repos", "list"); code != 0 || strings.Contains(out, "HARNESS") {
		t.Errorf("list with no harness named: exit %d %q", code, out)
	}
}

// agentd's five keys: each flag sets its key, default removes it; a bad word is a usage error, a value out of its rule
// the plan's refusal.
func TestReposSetTakesAgentdsFiveKeys(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	code, out, errOut := w.run("repos", "set", "o/r", "--new-thread-hint", "false", "--plan-first", "true",
		"--keep-plan", "false", "--plan-folder", "docs/plans", "--handoff-tokens", "400000", "--yes")
	if code != 0 || out != applied+"updated o/r (new_thread_hint, plan_first, keep_plan, plan_folder, handoff_tokens)\n" {
		t.Fatalf("set: exit %d %q %q", code, out, errOut)
	}
	src := mustRead(t, w.src)
	for _, want := range []string{`"new_thread_hint": false`, `"plan_first": true`, `"keep_plan": false`,
		`"plan_folder": "docs/plans"`, `"handoff_tokens": 400000`} {
		if !strings.Contains(src, want) {
			t.Errorf("no %s in %s", want, src)
		}
	}
	code, out, errOut = w.run("repos", "set", "o/r", "--new-thread-hint", "default", "--plan-first", "default",
		"--keep-plan", "default", "--plan-folder", "default", "--handoff-tokens", "default", "--json", "--yes")
	if code != 0 || out != `{"slug":"o/r","fields":["new_thread_hint","plan_first","keep_plan","plan_folder","handoff_tokens"]}`+"\n" {
		t.Fatalf("default: exit %d %q %q", code, out, errOut)
	}
	src = mustRead(t, w.src)
	for _, key := range []string{"new_thread_hint", "plan_first", "keep_plan", "plan_folder", "handoff_tokens"} {
		if strings.Contains(src, key) {
			t.Errorf("default left %s: %s", key, src)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"--plan-first", "maybe"}, 2, "--plan-first takes true, false or default"},
		{[]string{"--keep-plan", ""}, 2, "--keep-plan takes true, false or default"},
		{[]string{"--plan-folder", ""}, 2, "--plan-folder takes a folder, or default"},
		{[]string{"--handoff-tokens", "lots"}, 2, "--handoff-tokens takes a whole number of tokens, or default"},
		{[]string{"--handoff-tokens", "5", "--yes"}, 1, "the edited configuration is not valid, so nothing was changed"},
		{[]string{"--plan-folder", "../out", "--yes"}, 1, "the edited configuration is not valid, so nothing was changed"},
	} {
		code, _, errOut := w.run(append([]string{"repos", "set", "o/r"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d %q", c.args, code, errOut)
		}
	}
	if mustRead(t, w.src) != src {
		t.Error("a refusal changed the file")
	}
}

func TestReposSetChangesTheFieldsGiven(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	for _, slug := range []string{"o/r", "o/s"} {
		if code, _, errOut := w.run("repos", "add", slug, "--setup", "npm ci", "--yes"); code != 0 {
			t.Fatalf("add %s: exit %d %s", slug, code, errOut)
		}
	}
	code, out, errOut := w.run("repos", "set", "O/R", "--base", "dev", "--test", "make test", "--test", "make lint",
		"--setup", "", "--enabled", "false", "--timeout-min", "90", "--max-parallel-runs", "2", "--yes")
	if code != 0 || out != applied+"updated O/R (base, setup, test, timeout_min, enabled, max_parallel_runs)\n" {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	entry := func(i int) string {
		doc, err := box.ParseDoc([]byte(mustRead(t, w.src)))
		if err != nil {
			t.Fatal(err)
		}
		list, _ := box.FieldOf(doc, "repos").([]any)
		return strings.TrimSpace(string(box.FormatCompact(list[i])))
	}
	want := `{"slug":"o/r","base":"dev","setup":[],"test":["make test","make lint"],"timeout_min":90,"enabled":false,"max_parallel_runs":2}`
	if got := entry(0); got != want {
		t.Errorf("the entry:\n got %s\nwant %s", got, want)
	}
	if perm, _ := w.file(); perm != "600" || !strings.HasPrefix(entry(1), `{"slug":"o/s"`) {
		t.Errorf("mode %s, the other entry %s", perm, entry(1))
	}
	if code, out, _ := w.run("repos", "set", "o/r", "--max-parallel-runs", "none", "--json", "--yes"); code != 0 ||
		out != `{"slug":"o/r","fields":["max_parallel_runs"]}`+"\n" || strings.Contains(entry(0), "max_parallel_runs") {
		t.Errorf("none: exit %d %q %s", code, out, entry(0))
	}
	before := mustRead(t, w.src)
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"repos", "set", "o/none", "--base", "x"}, 1, "o/none is not configured. Run abox repos add o/none to add it"},
		{[]string{"repos", "set", "o/r"}, 2, "repos set needs at least one setting to change"},
		{[]string{"repos", "set", "nope", "--base", "x"}, 2, "repos set needs one repository, OWNER/REPO"},
		{[]string{"repos", "set", "o/r", "--max-parallel-runs", "0"}, 2, "--max-parallel-runs takes a number from 1, or none"},
		{[]string{"repos", "set", "o/r", "--enabled", "maybe"}, 2, "--enabled takes true or false"},
		{[]string{"repos", "set", "o/r", "--setting", "docker.compose=dev.yml"}, 2, "unknown option: --setting"},
		{[]string{"repos", "set", "o/r", "--timeout-min", "-5"}, 1, "the edited configuration is not valid, so nothing was changed"},
	} {
		code, _, errOut := w.run(c.args...)
		if code != c.code || !strings.Contains(errOut, c.err) {
			t.Errorf("%v: exit %d %q", c.args, code, errOut)
		}
	}
	if mustRead(t, w.src) != before {
		t.Error("a refusal changed the file")
	}

	lock := adminfiles.LockPath(w.home, "config")
	other, held, err := sys.TryLock(lock)
	if err != nil || !held {
		t.Fatal(err)
	}
	_ = other.Record([]byte(`{"user":"tester","pid":4242,"since":"2026-11-10 11:00:00 UTC"}`))
	code, _, errOut = w.run("repos", "set", "o/r", "--base", "x", "--yes")
	if code != 1 || !strings.Contains(errOut, "config.json is being edited in a terminal by tester since 2026-11-10 11:00:00 UTC") {
		t.Errorf("under a terminal's edit: exit %d %q", code, errOut)
	}
	if code, _, _ := w.run("repos", "remove", "o/s", "--yes"); code != 1 || mustRead(t, w.src) != before {
		t.Errorf("remove under a terminal's edit: exit %d", code)
	}
	other.Release()
	if code, _, errOut := w.run("repos", "set", "o/r", "--base", "x", "--yes"); code != 0 {
		t.Errorf("after the release: exit %d %q", code, errOut)
	}
}
