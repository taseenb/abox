package life

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/engine"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// backupWorld is a box with two extensions with data hooks (ext-b in the nightly backup) and each of abox's parts.
type backupWorld struct {
	t        *testing.T
	root     string
	p        box.Paths
	run      *systest.FakeRunner
	out, err bytes.Buffer
	hook     func(c sys.Cmd) sys.Result
	now      time.Time
	// given is what each restore hook got: "ID: its folder's dump"
	given []string
}

func newBackupWorld(t *testing.T) *backupWorld {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &backupWorld{t: t, root: root, p: pathsAt(t, root), run: &systest.FakeRunner{}, now: time.Date(2026, 11, 21, 3, 30, 0, 0, time.UTC)}
	w.hook = func(c sys.Cmd) sys.Result { fillDump(c); return sys.Result{} }
	cred := func(n string) string { return filepath.Join(w.p.Credstore, box.CredentialFile(n)) }
	slug := box.RepoSecretCredential("o/r", "TOKEN")
	files := map[string]string{
		w.p.Instance: `{"schema":"abox/instance@1","schema_version":1,"install_id":"id-1","secrets":{"key":"host","items":[` +
			`{"name":"github_token"},{"name":"provider_zai"},{"name":"opencode_server_password"},{"name":"` + slug + `"},{"name":"gone_one"}]},` +
			`"repo_secrets":[{"repo":"o/r","name":"TOKEN","class":"secret","credential":"` + slug + `"}],"extensions":{` +
			`"ext-a":{"version":"1.0.0","status":"installed","v":3,"origin":"abox","journal":[{"n":1,"kind":"credential","key":"x_key","undo":"remove","gen":1}]},` +
			`"ext-b":{"version":"2.0.0","status":"installed","v":3,"origin":"abox","journal":[{"n":2,"kind":"credential","key":"x_key","undo":"remove","gen":1}]}}}` + "\n",
		cred("github_token"): "sealed", cred("provider_zai"): "sealed", cred("opencode_server_password"): "sealed", cred(slug): "sealed",
		filepath.Join(root, "etc/machine-id"):                                         "m-1\n",
		filepath.Join(root, "home/tester/.abox/config.json"):                          `{"admin":true,"extensions":{"opencode":{}}}`,
		filepath.Join(root, "home/tester/.abox/prompts/run.md"):                       "prompt",
		filepath.Join(root, "dotfiles/agents/x.md"):                                   "agent",
		filepath.Join(box.OutsideCatalog(w.p), "ext-z/source.json"):                   "{}",
		filepath.Join(box.OutsideCatalog(w.p), ".staged/abc/x"):                       "waiting",
		filepath.Join(w.p.Home, ".local/state/abox/state.json"):                       `{"cursor":1}`,
		filepath.Join(w.p.Home, ".local/state/abox/runs.jsonl"):                       "{}\n",
		filepath.Join(w.p.Home, ".local/state/abox/trails/r1.json"):                   "{}",
		filepath.Join(root, "home/abox-agent/.local/share/abox/opencode/opencode.db"): "live",
		filepath.Join(w.p.Home, ".local/state/abox/decisions/t1.json"):                "decided",
		filepath.Join(w.p.Home, ".local/state/abox/handoffs/t1/2.json"):               "handoff",
		filepath.Join(w.p.Home, ".local/state/abox/handoffs/t1/earlier-1/1.json"):     "earlier",
	}
	for _, id := range []string{"ext-a", "ext-b"} {
		scheduled := map[string]string{"ext-a": "", "ext-b": `,"scheduled":true`}[id]
		dir := filepath.Join(w.p.Tree, "extensions", id)
		files[filepath.Join(dir, "extension.json")] = `{"id":"` + id + `","version":"1.0.0","name":"` + id + `","description":"A test.","icon":"icon.png",` +
			`"data":{"dirs":["/var/lib/` + id + `"],"backup":"hooks/backup","restore":"hooks/restore"` + scheduled + `}}`
		files[filepath.Join(dir, "icon.png")] = string(ext.PlaceholderIcon())
		for _, h := range []string{"backup", "restore"} {
			files[filepath.Join(dir, "hooks", h)] = "#!/bin/sh\n"
		}
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// the admin's harness folder is a link into a dotfiles checkout; a trail that is a link is left out
	for link, target := range map[string]string{
		filepath.Join(root, "home/tester/.abox/opencode"):          filepath.Join(root, "dotfiles"),
		filepath.Join(w.p.Home, ".local/state/abox/trails/evil"):   filepath.Join(root, "etc/machine-id"),
		filepath.Join(w.p.Home, ".local/state/abox/handoffs/evil"): filepath.Join(root, "etc"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	// the release's harness, whose manifest's admin.dir names the admin tree that backup and restore keep
	if err := sys.CopyTree(filepath.Join(repoRoot(t), "extensions", "opencode"), filepath.Join(w.p.Tree, "extensions", "opencode")); err != nil {
		t.Fatal(err)
	}
	unwrapHooks(w.run, filepath.Join(w.p.Tree, "extensions"))
	w.run.On("systemctl", "--version").Prints("systemd 255 (255.4-1ubuntu8)\n") // the sandbox's probe: no PrivatePIDs=
	w.run.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/hooks/backup") }).Responds(func(c sys.Cmd) sys.Result { return w.hook(c) })
	return w
}

func (w *backupWorld) session() (sys.Session, *apply.Box) {
	w.out.Reset()
	w.err.Reset()
	env := map[string]string{"ABOX_TEST": "1"}
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Out: &w.out, Err: &w.err, Getenv: func(k string) string { return env[k] },
		Now: func() time.Time { return w.now }}
	b := apply.New(context.Background(), s, w.p, false)
	b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	return s, b
}

func (w *backupWorld) backup(out string, scheduled bool, skip ...string) (string, error) {
	s, b := w.session()
	k := &BoxBackup{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"), Out: out, Skip: skip, Scheduled: scheduled}
	return k.Run()
}

// open checks the archive and extracts it; it returns the manifest and the extracted folder.
func (w *backupWorld) open(path string) (backup.Manifest, string) {
	w.t.Helper()
	a, err := backup.Open(path)
	if err != nil {
		w.t.Fatal(err)
	}
	dir := w.t.TempDir()
	if err := a.Extract(dir); err != nil {
		w.t.Fatal(err)
	}
	return a.Manifest, dir
}

func partNames(m backup.Manifest) string {
	var names []string
	for _, p := range m.Parts {
		names = append(names, p.Name)
	}
	return strings.Join(names, " ")
}

func TestBoxBackupHoldsAboxsPartsAndTheExtensionsData(t *testing.T) {
	w := newBackupWorld(t)
	dest, err := w.backup("", false)
	if err != nil || dest != filepath.Join(engine.FinalBackups(w.p), "abox-20261121T033000Z.tar.gz") {
		t.Fatalf("%q %v\n%s", dest, err, w.err.String())
	}
	m, dir := w.open(dest)
	if got := partNames(m); got != "abox/admin abox/instance.json abox/catalog abox/agentd credentials ext/ext-a ext/ext-b" {
		t.Errorf("parts: %s", got)
	}
	slug := box.RepoSecretCredential("o/r", "TOKEN")
	want := []backup.Credential{{Name: "github_token"}, {Name: "provider_zai", Meaning: "provider zai's API key"},
		{Name: slug, Meaning: "repository secret o/r TOKEN"}}
	if !slices.Equal(m.Credentials, want) || m.Host != (backup.Host{InstallID: "id-1", MachineID: "m-1", KeyMode: "host"}) || len(m.LeftOut) != 0 {
		t.Errorf("credentials %+v host %+v left out %+v", m.Credentials, m.Host, m.LeftOut)
	}
	for rel, body := range map[string]string{
		"abox/admin/config.json": `{"admin":true,"extensions":{"opencode":{}}}`, "abox/admin/prompts/run.md": "prompt", "abox/admin/opencode/agents/x.md": "agent",
		"abox/catalog/ext-z/source.json": "{}", "abox/agentd/state.json": `{"cursor":1}`, "abox/agentd/trails/r1.json": "{}",
		"abox/agentd/decisions/t1.json": "decided", "abox/agentd/handoffs/t1/2.json": "handoff", "abox/agentd/handoffs/t1/earlier-1/1.json": "earlier",
		"credentials/" + box.CredentialFile("github_token"): "sealed", "ext/ext-a/dump": "rows", "ext/ext-b/dump": "rows",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, rel)); err != nil || string(got) != body {
			t.Errorf("%s: %q %v", rel, got, err)
		}
	}
	// OpenCode's database is the opencode extension's data: the core's archive has no part of it
	for _, rel := range []string{"abox/opencode", "abox/catalog/.staged", "abox/agentd/trails/evil", "abox/agentd/handoffs/evil", "credentials/" + box.CredentialFile("opencode_server_password")} {
		if _, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
			t.Errorf("%s is in the archive", rel)
		}
	}
	if !strings.Contains(w.err.String(), "credential gone_one is recorded but") {
		t.Errorf("stderr: %s", w.err.String())
	}
	if _, err := os.Lstat(filepath.Join(w.root, "home/abox-agent/.local/share/abox/backup")); err == nil {
		t.Error("the agents' copy stayed")
	}
}

func TestBoxBackupRules(t *testing.T) {
	for _, c := range []struct {
		name      string
		scheduled bool
		skip      []string
		hook      func(sys.Cmd) sys.Result
		parts     string
		leftOut   []backup.LeftOut
		err       string
	}{
		{name: "skip", skip: []string{"ext-a"}, parts: "ext/ext-b", leftOut: []backup.LeftOut{{Ext: "ext-a", Why: "--skip"}}},
		{name: "unknown skip", skip: []string{"nope"}, err: "--skip nope: not an installed extension with a data.backup hook"},
		{name: "scheduled", scheduled: true, parts: "ext/ext-b", leftOut: []backup.LeftOut{{Ext: "ext-a", Why: "not in the nightly backup"}}},
		{name: "empty", hook: func(sys.Cmd) sys.Result { return sys.Result{} },
			leftOut: []backup.LeftOut{{Ext: "ext-a", Why: "nothing to back up"}, {Ext: "ext-b", Why: "nothing to back up"}}},
		{name: "failed", hook: func(sys.Cmd) sys.Result { return sys.Result{ExitCode: 2} },
			err: "could not back up extension ext-a's data (hook hooks/backup failed (exit 2)). Nothing was written. Add --skip ext-a to back up the rest"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newBackupWorld(t)
			if c.hook != nil {
				w.hook = c.hook
			}
			dest, err := w.backup("", c.scheduled, c.skip...)
			if c.err != "" {
				entries, _ := os.ReadDir(engine.FinalBackups(w.p))
				if err == nil || err.Error() != c.err || len(entries) != 0 {
					t.Fatalf("%v, left %v", err, entries)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			m, _ := w.open(dest)
			var ext []string
			for _, p := range m.Parts {
				if p.Ext != nil {
					ext = append(ext, p.Name)
				}
			}
			if strings.Join(ext, " ") != c.parts || !slices.Equal(m.LeftOut, c.leftOut) || m.Scheduled != c.scheduled {
				t.Errorf("parts %v left out %+v scheduled %v", ext, m.LeftOut, m.Scheduled)
			}
		})
	}
}

func TestBoxBackupKeepsOneArchiveInItsFolderAndAnyInOut(t *testing.T) {
	w := newBackupWorld(t)
	first, err := w.backup("", false)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(w.root, "elsewhere")
	if _, err := w.backup(out, false); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(time.Hour)
	second, err := w.backup("", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.backup(out, false); err != nil {
		t.Fatal(err)
	}
	if got := backup.Newest(engine.FinalBackups(w.p), BoxArchive); got != second || first == second {
		t.Errorf("newest %s", got)
	}
	for dir, n := range map[string]int{engine.FinalBackups(w.p): 2, out: 4} { // each archive with its .sha256
		if entries, _ := os.ReadDir(dir); len(entries) != n {
			t.Errorf("%s holds %d entries", dir, len(entries))
		}
	}
}

func TestAScheduledBackupOfABusyBoxIsNotAnError(t *testing.T) {
	w := newBackupWorld(t)
	lock, err := sys.AcquireApplyLock(context.Background(), w.p.Etc, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if dest, err := w.backup("", true); dest != "" || err != nil || w.out.String() != "another abox is changing this box: no backup tonight\n" {
		t.Errorf("%q %v %q", dest, err, w.out.String())
	}
}

// A restore's report says whose credential each one is, every extension's alike (the chassis names no host's).
func TestABackupNamesEachExtensionsCredential(t *testing.T) {
	cat := ext.Catalog{"forge": {ID: "forge", Credentials: map[string]ext.Credential{"forge_token": {Supplied: true}}},
		"github": {ID: "github", Credentials: map[string]ext.Credential{"github_token": {Supplied: true}}}}
	for name, want := range map[string]string{"forge_token": "extension forge's credential", "github_token": "extension github's credential"} {
		if got := meaning(name, nil, cat); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// shown records a run's lines as a command shows them: "✓ words", "✗ words", "! words"; a step that ends with no
// words (a wait) leaves none.
type shown struct{ lines []string }

func (s *shown) Start(string) func(bool, string) {
	return func(ok bool, words string) {
		switch {
		case words == "":
		case ok:
			s.lines = append(s.lines, "✓ "+words)
		default:
			s.lines = append(s.lines, "✗ "+words)
		}
	}
}

func (s *shown) Warn(words string) { s.lines = append(s.lines, "! "+words) }

// quietSession is the world's session as a quiet command's: its output is what the user sees, the long lines the
// details.
func (w *backupWorld) quietSession() (sys.Session, *apply.Box, *bytes.Buffer) {
	s, b := w.session()
	details := &bytes.Buffer{}
	s.Out = sys.Detailed(&w.out, details)
	return s, b, details
}

// The backup shows a line per part (an extension with nothing to back up is a warning); the hooks' and the parts'
// own lines are the details.
func TestBoxBackupShowsALinePerPart(t *testing.T) {
	for _, c := range []struct {
		name  string
		hook  func(sys.Cmd) sys.Result
		lines []string
	}{
		{name: "data", lines: []string{"✓ extension ext-a's data", "✓ extension ext-b's data", "✓ abox's data"}},
		{name: "nothing", hook: func(c sys.Cmd) sys.Result { return sys.Result{Stdout: []byte("the hook's own line\n")} },
			lines: []string{"! extension ext-a: no data to back up", "! extension ext-b: no data to back up", "✓ abox's data"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newBackupWorld(t)
			if c.hook != nil {
				w.hook = c.hook
			}
			s, b, details := w.quietSession()
			p := &shown{}
			k := &BoxBackup{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"), Progress: p}
			if dest, err := k.Run(); err != nil || dest == "" {
				t.Fatalf("%q %v\n%s", dest, err, w.err.String())
			}
			if !slices.Equal(p.lines, c.lines) {
				t.Errorf("lines %q, want %q", p.lines, c.lines)
			}
			if w.out.Len() != 0 || !strings.Contains(details.String(), "   backing up abox's data\n") {
				t.Errorf("shown %q, details %q", w.out.String(), details.String())
			}
		})
	}
}

// foldersFS calls made with each folder the backup makes: the moment between agentd's list and a file's copy.
type foldersFS struct {
	sys.FS
	made func(path string)
}

func (f foldersFS) EnsureDir(path string, mode fs.FileMode) error {
	f.made(path)
	return f.FS.EnsureDir(path, mode)
}

// A trail, a decision log or a handoff that agentd removes between the list and the copy is skipped; its state gone, or
// a file that cannot be copied, still fails the backup.
func TestABackupSkipsWhatAgentdRemovedMeanwhile(t *testing.T) {
	run := func(change func(state string)) (*backupWorld, string, error) {
		w := newBackupWorld(t)
		s, b := w.session()
		done := false
		s.FS = foldersFS{s.FS, func(path string) {
			if !done && strings.HasSuffix(path, "abox/agentd") {
				done = true
				change(filepath.Join(w.p.Home, ".local/state/abox"))
			}
		}}
		k := &BoxBackup{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"), Scheduled: true}
		path, err := k.Run()
		return w, path, err
	}
	remove := func(names ...string) func(string) {
		return func(state string) {
			for _, n := range names {
				if err := os.RemoveAll(filepath.Join(state, n)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	w, path, err := run(remove("trails/r1.json", "decisions", "handoffs/t1/2.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, dir := w.open(path)
	for name, want := range map[string]bool{"state.json": true, "trails/r1.json": false, "decisions/t1.json": false, "handoffs/t1/2.json": false,
		"handoffs/t1/earlier-1/1.json": true} {
		if _, err := os.Stat(filepath.Join(dir, "abox", "agentd", name)); (err == nil) != want {
			t.Errorf("%s in the archive: %v, want %v", name, err == nil, want)
		}
	}
	if _, _, err := run(remove("state.json")); err == nil || !strings.Contains(err.Error(), "cannot copy") {
		t.Errorf("no state: %v", err)
	}
	link := func(state string) {
		remove("trails/r1.json")(state)
		if err := os.Symlink("../state.json", filepath.Join(state, "trails/r1.json")); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := run(link); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("a trail that became a link: %v", err)
	}
}
