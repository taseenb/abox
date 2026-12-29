package life

import (
	"context"
	"errors"
	"fmt"
	"github.com/taseenb/abox/cli/internal/engine"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// restoreWorld is a backed-up box changed since (newer config and database; two credentials, ext-z gone); the probe opens provider_zai only.
func restoreWorld(t *testing.T) (*backupWorld, string) {
	w := newBackupWorld(t)
	dest, err := w.backup("", false)
	if err != nil {
		t.Fatal(err)
	}
	cred := func(n string) string { return filepath.Join(w.p.Credstore, box.CredentialFile(n)) }
	w.write(filepath.Join(w.root, "home/tester/.abox/config.json"), `{"admin":"new"}`)
	w.write(filepath.Join(w.root, "home/abox-agent/.local/share/abox/opencode/opencode.db"), "newer")
	for _, p := range []string{cred("provider_zai"), cred(box.RepoSecretCredential("o/r", "TOKEN")), filepath.Join(box.OutsideCatalog(w.p), "ext-z")} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	w.run.On("systemctl").Responds(func(sys.Cmd) sys.Result { return sys.Result{} })
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		if slices.ContainsFunc(c.Args, func(a string) bool { return strings.HasPrefix(a, "--property=LoadCredentialEncrypted=provider_zai:") }) {
			return sys.Result{}
		}
		return sys.Result{ExitCode: 1}
	})
	w.run.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/hooks/restore") }).Responds(func(c sys.Cmd) sys.Result {
		dump, _ := os.ReadFile(filepath.Join(c.Args[len(c.Args)-1], "dump"))
		w.given = append(w.given, filepath.Base(filepath.Dir(filepath.Dir(c.Name)))+": "+string(dump))
		return sys.Result{}
	})
	return w, dest
}

// The admin's own harness files come back into the folder that the harness's manifest names, and the box deploys them.
func TestBoxRestoreBringsTheAdminsHarnessFiles(t *testing.T) {
	w, dest := restoreWorld(t)
	home := filepath.Join(w.root, "home/tester")
	src := filepath.Join(home, ".abox", "opencode")
	if err := os.Remove(src); err != nil { // the world's link into a dotfiles checkout, which a restore leaves alone
		t.Fatal(err)
	}
	if err := w.restore(dest, false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if got := w.read(filepath.Join(src, "agents/x.md")); got != "agent" {
		t.Fatalf("restored: %q", got)
	}
	s, b := w.session()
	w.write(w.p.ConfigDeployed, `{"extensions":{"opencode":{}}}`+"\n") // names the harness
	if got := apply.AdminSourceOf(s.FS, w.p, home); got != src {
		t.Fatalf("the admin source: %q", got)
	}
	set, problems, err := b.ReadAdmin(src)
	if err != nil || problems != nil {
		t.Fatalf("the restored tree: %v %q", err, problems)
	}
	if err := b.DeployAdmin(set); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if got := w.read(filepath.Join(w.p.Etc, "opencode-admin/agents/x.md")); got != "agent" {
		t.Errorf("deployed: %q", got)
	}
}

func (w *backupWorld) engine() *engine.Extensions {
	w.t.Helper()
	s, b := w.session()
	e := &engine.Extensions{Ctx: context.Background(), S: s, P: w.p, B: b, Dir: apply.CatalogDir(w.p.Tree)}
	if err := e.Load(); err != nil {
		w.t.Fatal(err)
	}
	return e
}

func (w *backupWorld) write(path, body string) {
	w.t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *backupWorld) read(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func (w *backupWorld) restore(archive string, dry bool, applied error) error {
	s, b := w.session()
	k := &BoxRestore{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"), Archive: archive, DryRun: dry,
		Apply: func() error { fmt.Fprintln(s.Out, "   (applied)"); return applied }}
	return k.Run()
}

func TestBoxRestorePutsTheBoxBackInOrder(t *testing.T) {
	w, dest := restoreWorld(t)
	if err := w.restore("", false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	out := w.out.String()
	at := -1
	for _, step := range []string{"   credentials", "the admin's configuration", "the outside catalog", "(applied)", "restoring extension ext-a",
		"restoring extension ext-b", "agentd's state", "came back", "   kept: ", "did not come back"} {
		i := strings.Index(out, step)
		if i < at {
			t.Fatalf("%q out of order:\n%s", step, out)
		}
		at = i
	}
	for _, said := range []string{"   kept: github_token: the one already here\n",
		"   kept: extension ext-a's data from before the restore: " + engine.FinalBackups(w.p) + "/ext-a/before-restore-20261121T033000Z.tar.gz\n", "came back: provider zai's API key (provider_zai)\n",
		"did not come back: repository secret o/r TOKEN", "/home/tester/.abox/opencode: a link, left alone"} {
		if !strings.Contains(out, said) {
			t.Errorf("no %q in:\n%s", said, out)
		}
	}
	if strings.Contains(out, "came back: github_token") {
		t.Errorf("a kept credential under came back:\n%s", out)
	}
	admin, db := filepath.Join(w.root, "home/tester/.abox"), filepath.Join(w.root, "home/abox-agent/.local/share/abox/opencode/opencode.db")
	// OpenCode's database is the opencode extension's (its restore hook): the core leaves it as it is
	if w.read(db) != "newer" {
		t.Errorf("the core touched OpenCode's database: %q", w.read(db))
	}
	for path, want := range map[string]string{
		filepath.Join(w.p.Credstore, box.CredentialFile("provider_zai")):        "sealed",
		filepath.Join(admin, "config.json"):                                     `{"admin":true,"extensions":{"opencode":{}}}`,
		filepath.Join(admin, "backups/config.json.20261121T033000.000Z"):        `{"admin":"new"}`,
		filepath.Join(admin, "backups/prompts.20261121T033000.000Z/run.md"):     "prompt",
		filepath.Join(admin, "prompts/run.md"):                                  "prompt",
		filepath.Join(box.OutsideCatalog(w.p), "ext-z/source.json"):             "{}",
		filepath.Join(w.p.Home, ".local/state/abox/restore/state.json"):         `{"cursor":1}`,
		filepath.Join(w.p.Home, ".local/state/abox/restore/trails/r1.json"):     "{}",
		filepath.Join(w.p.Home, ".local/state/abox/restore/handoffs/t1/2.json"): "handoff",
		filepath.Join(w.p.Home, ".local/state/abox/restore/decisions/t1.json"):  "decided",
		w.p.Paused: "",
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if !slices.Equal(w.given, []string{"ext-a: rows", "ext-b: rows"}) {
		t.Errorf("the hooks got %q", w.given)
	}
	if info, err := os.Lstat(filepath.Join(admin, "opencode")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("the linked folder was replaced")
	}
	var units []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "systemctl ") && c != "systemctl --version" { // the sandbox's probe of systemd
			units = append(units, c)
		}
	}
	if want := []string{"systemctl stop abox-agentd.service", "systemctl restart abox-agentd.service"}; !slices.Equal(units, want) {
		t.Errorf("systemctl: %v", units)
	}
	// the archive, its checksum, and a folder for each extension's replaced data
	if entries, _ := os.ReadDir(engine.FinalBackups(w.p)); len(entries) != 4 || dest == "" ||
		slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), ".staging-") }) {
		t.Errorf("the staging stayed: %v", entries)
	}
}

// madeBy: the box's archive with another release in its manifest.
func madeBy(version string) func(*backupWorld, string) string {
	return func(w *backupWorld, dest string) string {
		m, dir := w.open(dest)
		m.Abox = version
		out := filepath.Join(w.t.TempDir(), filepath.Base(dest))
		if err := backup.Write(out, dir, m); err != nil {
			w.t.Fatal(err)
		}
		return out
	}
}

func TestBoxRestoreRules(t *testing.T) {
	for _, c := range []struct {
		name    string
		archive func(w *backupWorld, dest string) string
		dry     bool
		applied error
		err     string
		said    string
	}{
		{name: "dry run", dry: true, said: "dry run: nothing was changed"},
		{name: "a failed part goes on", applied: errors.New("boom"), err: "the restore did not finish: config sync (then `sudo abox config sync`)", said: "came back: agentd's state"},
		{name: "no archive", archive: func(w *backupWorld, dest string) string {
			_ = os.Remove(dest)
			return ""
		}, err: "no archive in"},
		{name: "an extension's archive", archive: func(w *backupWorld, _ string) string {
			dest, err := w.engine().ExtBackup("ext-a", filepath.Join(w.root, "x"))
			if err != nil {
				w.t.Fatal(err)
			}
			return dest
		}, err: "is an extension's archive: `abox ext restore ID"},
		{name: "an older release's archive", archive: madeBy("0.43.0"), dry: true, err: "was made by abox 0.43.0, and this release restores only a backup made by 0.43.1 or later"},
		{name: "the oldest release's archive", archive: madeBy("0.43.1"), dry: true, said: "dry run: nothing was changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, dest := restoreWorld(t)
			archive := ""
			if c.archive != nil {
				archive = c.archive(w, dest)
			}
			err := w.restore(archive, c.dry, c.applied)
			if (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) || !strings.Contains(w.out.String(), c.said) {
				t.Fatalf("%v\n%s", err, w.out.String())
			}
			_, paused := os.Lstat(w.p.Paused)
			if c.dry && (paused == nil || w.read(filepath.Join(w.root, "home/tester/.abox/config.json")) != `{"admin":"new"}`) {
				t.Error("a dry run changed the box")
			}
		})
	}
	if !newerRelease("1.2.4", "1.2.3") || newerRelease("1.2.3", "1.2.3-dev") || newerRelease("1.2.2", "1.2.3") || newerRelease("1.2.4", "dev") {
		t.Error("newerRelease")
	}
}

func TestExtRestoreTakesAFolderAnArchiveOrTheNewest(t *testing.T) {
	w, dest := restoreWorld(t)
	folder := filepath.Join(w.root, "old-dump")
	_ = os.MkdirAll(folder, 0o700)
	w.write(filepath.Join(folder, "dump"), "by hand")
	for _, from := range []string{folder, dest, ""} {
		if got, err := w.engine().ExtRestore("ext-a", from, false); err != nil || (from != "" && got.From != from) || (from == "" && got.From != dest) {
			t.Fatalf("%q: %q %v", from, got, err)
		}
	}
	if !slices.Equal(w.given, []string{"ext-a: by hand", "ext-a: rows", "ext-a: rows"}) {
		t.Errorf("the hook got %q", w.given)
	}
	if _, err := w.engine().ExtRestore("nope", "", false); err == nil || err.Error() != "nope is not an installed extension with a data.restore hook" {
		t.Errorf("%v", err)
	}
}

// With no archive named, the one made last is restored: the extension's own after an older whole-box one, and an older
// whole-box one when the newest has no part of the extension.
func TestExtRestoreTakesTheArchiveMadeLast(t *testing.T) {
	w, boxArchive := restoreWorld(t)
	restored := func(want string) {
		t.Helper()
		if got, err := w.engine().ExtRestore("ext-a", "", false); err != nil || got.From != want {
			t.Errorf("restored %q (%v), want %q", got, err, want)
		}
	}
	dir := engine.FinalBackups(w.p)
	without := filepath.Join(dir, "abox-20261121T040000Z.tar.gz")
	if err := backup.Write(without, t.TempDir(), backup.Manifest{Kind: backup.KindBox, CreatedAt: "2026-11-21T04:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	restored(boxArchive)
	w.now = w.now.Add(time.Hour)
	own, err := w.engine().ExtBackup("ext-a", "")
	if err != nil {
		t.Fatal(err)
	}
	restored(own)
}

// The restore keeps agentd's state folder at the mode the box converges it to (0750: the web reads it).
func TestBoxRestoreKeepsTheStateFoldersMode(t *testing.T) {
	w, _ := restoreWorld(t)
	state := box.AgentdStateDir(w.p)
	if err := os.MkdirAll(state, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, box.WebReadDirMode); err != nil {
		t.Fatal(err)
	}
	if err := w.restore("", false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if info, err := os.Stat(state); err != nil || info.Mode().Perm() != box.WebReadDirMode {
		t.Errorf("agentd's state folder: %v %v", info.Mode().Perm(), err)
	}
}
