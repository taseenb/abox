package life

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/engine"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type upgradeBox struct {
	t        *testing.T
	root     string
	p        box.Paths
	run      *systest.FakeRunner
	out, err bytes.Buffer
	u        *Upgrade
}

// upgradeBoxConfig: the box's deployed configuration, naming its harness (one that names none has none).
const upgradeBoxConfig = `{"schema_version":4,"extensions":{"opencode":{}}}` + "\n"

func newUpgradeBox(t *testing.T) *upgradeBox {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &upgradeBox{t: t, root: root, run: &systest.FakeRunner{}}
	b.p = pathsAt(t, b.root)
	unwrapHooks(b.run, filepath.Join(b.p.Tree, "extensions"))
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(b.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"extensions":{"hindsight":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}}}`+"\n", 0o644)
	write(filepath.Join(b.p.Etc, "config.json"), upgradeBoxConfig, 0o644)
	write(filepath.Join(b.p.Tree, "VERSION"), "1.2.3-dev\n", 0o444)
	write(filepath.Join(b.p.Bin, "abox"), "#!/bin/sh\n", 0o755)
	write(filepath.Join(b.p.Systemd, "abox-opencode.service"), "[Unit]\n", 0o644)
	write(filepath.Join(b.p.Systemd, "abox-agentd.service"), "[Unit]\n", 0o644)
	write(filepath.Join(b.p.Systemd, "other.service"), "[Unit]\n", 0o644)
	wants := filepath.Join(b.p.Systemd, "multi-user.target.wants")
	if err := os.MkdirAll(wants, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(b.p.Systemd, "abox-agentd.service"), filepath.Join(wants, "abox-agentd.service")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(b.root, "home/tester/.abox/config.json"), `{"admin":true}`+"\n", 0o600)
	write(filepath.Join(b.p.Home, ".local/state/abox/state.json"), `{"marker":"before"}`+"\n", 0o640)
	b.u = &Upgrade{Ctx: context.Background(), P: b.p, Test: true, Admin: "tester", AdminHome: filepath.Join(b.root, "home/tester"),
		S: sys.Session{FS: sys.OSFS{NoSync: true}, Runner: b.run, Out: &b.out, Err: &b.err,
			Now: func() time.Time { return time.Date(2026, 11, 14, 1, 2, 3, 0, time.UTC) }}}
	return b
}

func (b *upgradeBox) units(active ...string) {
	for _, a := range active {
		b.run.On("systemctl", "is-active", "--quiet", a)
		b.run.On("systemctl", "is-enabled", a).Prints("enabled\n")
	}
	b.run.On("systemctl", "is-active").Exits(3)
	b.run.On("systemctl", "is-enabled").Prints("disabled\n").Exits(1)
	b.run.On("systemctl", "--version").Prints("systemd 255 (255.4-1ubuntu8)\n") // the sandbox's probe: no PrivatePIDs=
	b.run.On("systemctl")
	b.run.OnCmd(memoryHook("backup")).Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(filepath.Join(c.Args[4], "hindsight-20261114-010203.dump"), []byte("PGDMP"), 0o600)
		return sys.Result{}
	})
}

func memoryHook(role string) func(sys.Cmd) bool {
	return func(c sys.Cmd) bool {
		return strings.HasSuffix(c.Name, "/node") && len(c.Args) == 5 && strings.HasSuffix(c.Args[0], "/runner/src/extmain.ts") &&
			c.Args[1] == role && strings.HasSuffix(c.Args[3], "/hindsight/main.ts")
	}
}

// memory: Memory's catalog in the tree, installed with its up hook run.
func (b *upgradeBox) memory() {
	b.t.Helper()
	if err := os.CopyFS(filepath.Join(b.p.Tree, "extensions"), os.DirFS(filepath.Join(repoRoot(b.t), "extensions"))); err != nil {
		b.t.Fatal(err)
	}
	data, err := os.ReadFile(b.p.Instance)
	if err != nil {
		b.t.Fatal(err)
	}
	installed := `"hindsight":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}`
	if !strings.Contains(string(data), installed) {
		b.t.Fatalf("no record of Memory to run its up hook in:\n%s", data)
	}
	data = []byte(strings.Replace(string(data), installed, strings.TrimSuffix(installed, "}")+
		`,"journal":[{"n":1,"kind":"credential","key":"x_key","undo":"remove","gen":1}]}`, 1))
	if err := os.WriteFile(b.p.Instance, data, 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *upgradeBox) read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return "(absent)"
	}
	return string(data)
}

func TestSnapshotKeepsTheBox(t *testing.T) {
	b := newUpgradeBox(t)
	b.memory()
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src/release")
	if err != nil {
		t.Fatalf("%v\n%s%s", err, b.out.String(), b.err.String())
	}
	if filepath.Base(dir) != "20261114T010203Z" {
		t.Errorf("snapshot directory %s", dir)
	}
	for _, f := range []string{"etc/instance.json", "etc/config.json", "tree/VERSION", "units/abox-opencode.service",
		"units/multi-user.target.wants/abox-agentd.service", "admin-config.json", "state.json", "data/hindsight/hindsight-20261114-010203.dump"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err != nil {
			t.Errorf("the snapshot has no %s", f)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "units/other.service")); err == nil {
		t.Error("a unit that is not abox's was snapshotted")
	}
	if li, _ := os.Lstat(filepath.Join(dir, "units/multi-user.target.wants/abox-agentd.service")); li == nil || li.Mode()&os.ModeSymlink == 0 {
		t.Error("the enablement link is not kept as a link")
	}
	rec, _ := os.Stat(filepath.Join(dir, "snapshot.json"))
	if rec == nil || rec.Mode().Perm() != 0o600 {
		t.Errorf("the record is not 0600: %v", rec)
	}
	want := box.UpgradeSnapshot{At: "2026-11-14T01:02:03Z", From: "1.2.3-dev", To: "unknown", Source: "/src/release", Dir: dir,
		AdminConfig: dir + "/admin-config.json", State: dir + "/state.json", Dumps: map[string]string{"hindsight": dir + "/data/hindsight"},
		Active: []string{"abox-opencode.service"}, Enabled: []string{"abox-opencode.service"}}.Doc()
	if got := b.read(filepath.Join(dir, "snapshot.json")); got != string(box.Format(want)) {
		t.Errorf("record:\n%s\nwant\n%s", got, box.Format(want))
	}
	if st, _ := os.Stat(filepath.Join(dir, "state.json")); st == nil || st.Mode().Perm() != 0o640 {
		t.Errorf("state.json's mode was not kept: %v", st)
	}
	for _, line := range []string{"snapshotting configuration, tool tree and units under " + dir, "backing up extension hindsight's data"} {
		if !strings.Contains(b.out.String(), "   "+line+"\n") {
			t.Errorf("no %q in\n%s", line, b.out.String())
		}
	}
}

// A link planted at ~/.local/state/abox is never read through by the snapshot, nor written through by the rollback.
func TestSnapshotAndRollbackNeverFollowTheStateLink(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	outside := filepath.Join(b.root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "state.json"), []byte("root's secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(b.p.Home, ".local/state/abox")
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, stateDir); err != nil {
		t.Fatal(err)
	}
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "state.json")); err == nil {
		t.Error("the snapshot read the state through a planted link")
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"agent":"wrote this"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if b.u.restoreState(dir) {
		t.Error("the state was restored through a planted link")
	}
	if got := b.read(filepath.Join(outside, "state.json")); got != "root's secret\n" {
		t.Errorf("root wrote through the link: %q", got)
	}
}

func TestPruneKeepsThreeAndEveryInProgress(t *testing.T) {
	b := newUpgradeBox(t)
	root := b.u.SnapshotRoot()
	for i, status := range []string{"in-progress", "ok", "failed", "ok", "ok"} {
		d := filepath.Join(root, "s"+string(rune('1'+i)))
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "snapshot.json"), []byte(`{"status":"`+status+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(d, at, at); err != nil {
			t.Fatal(err)
		}
	}
	b.u.Prune()
	entries, _ := os.ReadDir(root)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != "s1 s3 s4 s5" {
		t.Errorf("kept %v, want s1 (in progress) and the newest three", names)
	}
}

func TestRollbackRestoresTheSnapshot(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(b.p.Tree, "VERSION"))
	_ = os.WriteFile(filepath.Join(b.p.Tree, "VERSION"), []byte("9.9.9\n"), 0o644)
	_ = os.WriteFile(filepath.Join(b.p.Tree, "new-file"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(b.p.Etc, "config.json"), []byte("new\n"), 0o644)
	_ = os.WriteFile(filepath.Join(b.p.Systemd, "abox-web.service"), []byte("[Unit]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(b.root, "home/tester/.abox/config.json"), []byte("new\n"), 0o600)
	_ = os.WriteFile(filepath.Join(b.p.Home, ".local/state/abox/state.json"), []byte("new\n"), 0o640)
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	checks := map[string]string{
		filepath.Join(b.p.Tree, "VERSION"):                      "1.2.3-dev\n",
		filepath.Join(b.p.Tree, "new-file"):                     "(absent)",
		filepath.Join(b.p.Etc, "config.json"):                   upgradeBoxConfig,
		filepath.Join(b.p.Systemd, "abox-web.service"):          "(absent)",
		filepath.Join(b.p.Systemd, "other.service"):             "[Unit]\n",
		filepath.Join(b.root, "home/tester/.abox/config.json"):  `{"admin":true}` + "\n",
		filepath.Join(b.p.Home, ".local/state/abox/state.json"): `{"marker":"before"}` + "\n",
	}
	for path, want := range checks {
		if got := b.read(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	calls := strings.Join(b.run.Calls(), "\n")
	for _, want := range []string{"systemctl stop abox-web.service", "systemctl disable --now abox-web.service",
		"systemctl enable abox-opencode.service", "systemctl start abox-opencode.service"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in the calls:\n%s", want, calls)
		}
	}
	if strings.Index(calls, "systemctl stop abox-agentd.service") > strings.Index(calls, "systemctl disable --now abox-web.service") {
		t.Error("the units were not stopped before the files went back")
	}
}

// the snapshot holds the agents' user manager's drop-in with the units
// (an abox-* entry at any depth), so a rollback brings back the one the failed upgrade changed, takes away the one it
// wrote, and leaves the manager's other drop-ins alone.
func TestTheRollbackHoldsTheUserManagersDropIn(t *testing.T) {
	for _, before := range []string{"[Service]\nInaccessiblePaths=-/old\n", ""} {
		b := newUpgradeBox(t)
		b.units("abox-opencode.service")
		dropIn := apply.UserWallDropIn(b.p, "1002")
		other := filepath.Join(filepath.Dir(dropIn), "other.conf")
		if err := os.MkdirAll(filepath.Dir(dropIn), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(other, []byte("theirs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if before != "" {
			if err := os.WriteFile(dropIn, []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		dir, err := b.u.CreateSnapshot("/src")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dropIn, []byte("[Service]\nInaccessiblePaths=-/new\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		b.run = &systest.FakeRunner{}
		b.u.S.Runner = b.run
		b.units("abox-opencode.service")
		if !b.u.Rollback(dir) {
			t.Fatalf("the rollback did not verify:\n%s", b.err.String())
		}
		want := before
		if want == "" {
			want = "(absent)"
		}
		if got := b.read(dropIn); got != want {
			t.Errorf("the drop-in after the rollback: %q, want %q", got, want)
		}
		if got := b.read(other); got != "theirs\n" {
			t.Errorf("the manager's other drop-in: %q", got)
		}
	}
}

// The rollback starts each core unit the snapshot recorded active, when the restored box has its unit file.
func TestRollbackStartsTheRecordedSockets(t *testing.T) {
	for _, unit := range []string{box.WorkspaceSocketUnit, box.AdminSocketUnit, box.SecretsProxyUnit} {
		for _, c := range []struct {
			name           string
			file, upBefore bool
			want           bool
		}{
			{"active", true, true, true},
			{"not active", true, false, false},
			{"no unit file", false, true, false},
		} {
			t.Run(unit+"/"+c.name, func(t *testing.T) {
				b := newUpgradeBox(t)
				if c.file {
					_ = os.WriteFile(filepath.Join(b.p.Systemd, unit), []byte("[Unit]\n"), 0o644)
				}
				before := []string{"abox-opencode.service"}
				if c.upBefore {
					before = append(before, unit)
				}
				b.units(before...)
				dir, err := b.u.CreateSnapshot("/src")
				if err != nil {
					t.Fatal(err)
				}
				b.run = &systest.FakeRunner{}
				b.u.S.Runner = b.run
				b.units("abox-opencode.service", unit)
				if !b.u.Rollback(dir) {
					t.Fatalf("the rollback did not verify:\n%s", b.err.String())
				}
				calls := strings.Join(b.run.Calls(), "\n")
				if started := strings.Contains(calls, "systemctl enable "+unit) && strings.Contains(calls, "systemctl start "+unit); started != c.want {
					t.Errorf("started %v:\n%s", started, calls)
				}
			})
		}
	}
	b := newUpgradeBox(t)
	_ = os.WriteFile(filepath.Join(b.p.Systemd, box.SecretsProxyUnit), []byte("[Service]\n"), 0o644)
	b.units("abox-opencode.service", box.SecretsProxyUnit)
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	if b.u.Rollback(dir) {
		t.Fatal("a rollback whose secrets proxy stayed down said it verified")
	}
	if want := "restored units that did not become active: " + box.SecretsProxyUnit + "\n"; !strings.Contains(b.err.String(), want) {
		t.Errorf("no %q in\n%s", want, b.err.String())
	}
}

// systemd refuses a unit's sixth start in five minutes: the rollback clears the counts before its first start, so the
// third failed upgrade in a row is rolled back like the first.
func TestTheRollbackClearsTheStartCounts(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	calls := b.run.Calls()
	reset, start := slices.Index(calls, "systemctl reset-failed abox-*"), slices.Index(calls, "systemctl start abox-opencode.service")
	if reset < 0 || start < reset {
		t.Errorf("reset at %d, start at %d:\n%s", reset, start, strings.Join(calls, "\n"))
	}
}

// The rollback sets the recorded directory modes back, never through a link planted at one.
func TestRollbackPutsTheDirectoryModesBack(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	state := filepath.Join(b.p.Home, ".local/state/abox")
	trails := filepath.Join(state, "trails")
	web := filepath.Join(state, "web")
	for _, d := range []string{trails, web, b.p.LogDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{state, trails, web, b.p.LogDir} {
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "modes.json")); st == nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the snapshot has no modes.json at 0600: %v", st)
	}
	if _, err := os.Lstat(filepath.Join(dir, "units/modes.json")); err == nil {
		t.Error("the modes went under units/, which the rollback copies into the systemd directory")
	}
	outside := filepath.Join(b.root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{state, trails, b.p.LogDir} {
		if err := os.Chmod(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(web); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, web); err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	if b.u.Rollback(dir) {
		t.Error("a rollback that could not set a mode back said it verified")
	}
	for _, d := range []string{state, trails, b.p.LogDir} {
		if st, _ := os.Stat(d); st == nil || st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, want 0700", d, st)
		}
	}
	if st, _ := os.Stat(outside); st == nil || st.Mode().Perm() != 0o755 {
		t.Errorf("the rollback set a mode through the planted link: %v", st)
	}
	if want := "could not set the mode of " + web + " back"; !strings.Contains(b.err.String(), want) {
		t.Errorf("no %q in\n%s", want, b.err.String())
	}
}

func TestRollbackSaysWhatItCouldNotVerify(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, "tree/VERSION"))
	if err := os.WriteFile(filepath.Join(dir, "tree/VERSION"), []byte("0.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "etc/instance.json"), []byte("{}"), 0o644)
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.run.On("systemctl", "is-active").Exits(3)
	b.run.On("systemctl")
	if b.u.Rollback(dir) {
		t.Fatal("a rollback that did not verify said it did")
	}
	for _, want := range []string{
		"abox: warning: restored units that did not become active: abox-opencode.service\n",
		"abox: warning: rollback restored abox 0.0.0, expected 1.2.3-dev\n",
		"abox: warning: the restored " + b.p.Instance + " is missing or invalid\n",
	} {
		if !strings.Contains(b.err.String(), want) {
			t.Errorf("no %q in\n%s", want, b.err.String())
		}
	}
	b.err.Reset()
	if err := os.RemoveAll(filepath.Join(dir, "etc")); err != nil {
		t.Fatal(err)
	}
	if b.u.Rollback(dir) || !strings.Contains(b.err.String(), "so nothing was rolled back") {
		t.Errorf("an incomplete snapshot was rolled back:\n%s", b.err.String())
	}
}

// Each extension with a data.backup hook whose up hook ran backs up into <snapshot>/data/<id>/; a failed backup aborts.
func TestSnapshotBacksUpTheInstalledExtensionsData(t *testing.T) {
	for _, fail := range []bool{false, true} {
		b := newUpgradeBox(t)
		catalog := filepath.Join(b.p.Tree, "extensions")
		for _, id := range []string{"ext-a", "ext-b", "ext-c"} {
			dir := filepath.Join(catalog, id)
			if err := os.MkdirAll(filepath.Join(dir, "hooks"), 0o755); err != nil {
				t.Fatal(err)
			}
			manifest := `{"id":"` + id + `","version":"1.0.0","name":"` + id + `","description":"A test.","icon":"icon.png",` +
				`"data":{"dirs":["/var/lib/` + id + `"],"backup":"hooks/backup","restore":"hooks/restore"}}`
			if id == "ext-c" { // no data hooks
				manifest = `{"id":"ext-c","version":"1.0.0","name":"c","description":"A test.","icon":"icon.png"}`
			}
			if err := os.WriteFile(filepath.Join(dir, "extension.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "icon.png"), ext.PlaceholderIcon(), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, h := range []string{"backup", "restore"} {
				if err := os.WriteFile(filepath.Join(dir, "hooks", h), []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		// ext-a is running, ext-b failed (its data are backed up all the same), ext-c has no data hooks
		if err := os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"extensions":{`+
			`"ext-a":{"version":"1.0.0","status":"installed","v":3,"origin":"abox","journal":[{"n":1,"kind":"unit","key":"abox-ext-a.service","undo":"remove","gen":1},{"n":2,"kind":"unit","key":"abox-ext-a-job.timer","undo":"remove","gen":1},{"n":3,"kind":"unit","key":"abox-ext-a-job.service","undo":"remove","gen":1},{"n":4,"kind":"unit","key":"abox-backup.service","undo":"remove","gen":1},{"n":5,"kind":"credential","key":"x_key","undo":"remove","gen":1}]},`+
			`"ext-b":{"version":"1.0.0","status":"failed","v":3,"origin":"abox"},`+
			`"ext-c":{"version":"1.0.0","status":"installed","v":3,"origin":"abox"}}}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var hooked []string
		b.run.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/hooks/backup") }).Responds(func(c sys.Cmd) sys.Result {
			hooked = append(hooked, strings.TrimPrefix(c.Name, catalog+"/")+" "+strings.Join(c.Args, " "))
			if fail {
				return sys.Result{ExitCode: 2}
			}
			fillDump(c)
			return sys.Result{}
		})
		b.units("abox-opencode.service", "abox-ext-a.service", "abox-ext-a-job.timer", "abox-ext-a-job.service", "abox-backup.service")
		for _, unit := range []string{"abox-ext-a.service", "abox-ext-a-job.timer", "abox-ext-a-job.service"} {
			if err := os.WriteFile(filepath.Join(b.p.Systemd, unit), []byte("[Unit]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		dir, err := b.u.CreateSnapshot("/src/release")
		if fail {
			if err == nil || !strings.Contains(b.err.String(), "abox: could not back up extension ext-a's data: hook hooks/backup failed (exit 2). Nothing was upgraded\n") {
				t.Errorf("a failed backup: %v\n%s", err, b.err.String())
			}
			if entries, _ := os.ReadDir(b.u.SnapshotRoot()); len(entries) != 0 {
				t.Errorf("the incomplete snapshot was kept: %v", entries)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%v\n%s%s", err, b.out.String(), b.err.String())
		}
		if want := []string{"ext-a/hooks/backup " + dir + "/data/ext-a", "ext-b/hooks/backup " + dir + "/data/ext-b"}; !slices.Equal(hooked, want) {
			t.Errorf("hooks run %q, want %q", hooked, want)
		}
		if rec := b.read(filepath.Join(dir, "snapshot.json")); !strings.Contains(rec, `"data_dumps": {
    "ext-a": "`+dir+`/data/ext-a",
    "ext-b": "`+dir+`/data/ext-b"
  }`) {
			t.Errorf("record: %s", rec)
		}
		want := `"active_units": [
    "abox-opencode.service",
    "abox-ext-a.service",
    "abox-ext-a-job.timer"
  ]`
		if rec := b.read(filepath.Join(dir, "snapshot.json")); !strings.Contains(rec, want) || !strings.Contains(rec, strings.Replace(want, "active_units", "enabled_units", 1)) {
			t.Errorf("units recorded: %s", rec)
		}
		if !strings.Contains(b.out.String(), "   backing up extension ext-a's data\n") {
			t.Errorf("not said:\n%s", b.out.String())
		}
		if err := os.RemoveAll(catalog); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, engine.ConvergeStartedFile), []byte("ext-c\next-a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var restored []string
		b.run = &systest.FakeRunner{}
		b.u.S.Runner = b.run
		unwrapHooks(b.run, catalog)
		b.run.OnCmd(func(c sys.Cmd) bool { return strings.HasSuffix(c.Name, "/hooks/restore") }).Responds(func(c sys.Cmd) sys.Result {
			restored = append(restored, strings.TrimPrefix(c.Name, catalog+"/")+" "+strings.Join(c.Args, " "))
			return sys.Result{}
		})
		b.units("abox-opencode.service", "abox-ext-a.service", "abox-ext-a-job.timer")
		if !b.u.Rollback(dir) {
			t.Fatalf("the rollback did not verify:\n%s", b.err.String())
		}
		if want := "ext-a/hooks/restore " + dir + "/data/ext-a"; !slices.Equal(restored, []string{want}) {
			t.Errorf("restore hooks run %q, want %q", restored, want)
		}
	}
}

// The rollback undoes what the failed upgrade added (a package, a credential); what the snapshot already had stays.
func TestRollbackUndoesWhatTheFailedUpgradeAdded(t *testing.T) {
	b := newUpgradeBox(t)
	record := func(journal string, n int) string {
		return `{"schema":"abox/instance@1","schema_version":1,"journal_n":` + strconv.Itoa(n) + `,"extensions":{` +
			`"ext-x":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","journal":[` + journal + `]},` +
			`"ext-y":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","journal":[` +
			`{"n":3,"kind":"package","key":"shared-pkg","data":{"provenance":"created"},"undo":"remove","gen":1}]},` +
			`"ext-z":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","journal":[` +
			`{"n":4,"kind":"package","key":"z-pkg","data":{"provenance":"created"},"undo":"remove","gen":1}]}}}` + "\n"
	}
	entry := func(n int, kind, key, data string) string {
		return `{"n":` + strconv.Itoa(n) + `,"kind":"` + kind + `","key":"` + key + `"` + data + `,"undo":"remove","gen":1}`
	}
	created := `,"data":{"provenance":"created"}`
	old := []string{entry(1, "package", "old-pkg", created), entry(2, "credential", "old_cred", "")}
	if err := os.WriteFile(b.p.Instance, []byte(record(strings.Join(old, ","), 4)), 0o644); err != nil {
		t.Fatal(err)
	}
	creds := map[string]string{}
	for _, name := range []string{"old_cred", "new_cred"} {
		creds[name] = filepath.Join(b.p.Credstore, box.CredentialFile(name))
		writeTestFile(t, creds[name], "sealed\n", 0o600)
	}
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	// the failed upgrade: ext-x's converge installed new-pkg, sealed new_cred, declares shared-pkg (ext-y's before) and
	// made old_cred again; ext-z's never started
	now := append(old[:1:1], entry(5, "package", "new-pkg", created), entry(6, "credential", "new_cred", ""),
		entry(7, "package", "shared-pkg", created), entry(8, "credential", "old_cred", ""))
	if err := os.WriteFile(b.p.Instance, []byte(record(strings.Join(now, ","), 9)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, engine.ConvergeStartedFile), []byte("ext-x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.units("abox-opencode.service")
	b.run.On("apt-get")
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	calls := b.run.Calls()
	var apt []string
	for _, c := range calls {
		if strings.HasPrefix(c, "apt-get") {
			apt = append(apt, c)
		}
	}
	if !slices.Equal(apt, []string{"apt-get -s remove new-pkg", "apt-get remove -y new-pkg"}) {
		t.Errorf("apt: %q", apt)
	}
	if there(t, creds["new_cred"]) || !there(t, creds["old_cred"]) {
		t.Errorf("the credentials: new_cred kept %v, old_cred kept %v", there(t, creds["new_cred"]), there(t, creds["old_cred"]))
	}
	if undo, restore := slices.Index(calls, "apt-get remove -y new-pkg"), slices.Index(calls, "systemctl daemon-reload"); undo < 0 ||
		undo < slices.Index(calls, "systemctl stop abox-opencode.service") || restore < undo {
		t.Errorf("not undone between the units' stop and the files' restore: %q", calls)
	}
	if !strings.Contains(b.out.String(), "undoing what the failed upgrade added to extension ext-x: credential new_cred, package new-pkg\n") {
		t.Errorf("not said:\n%s", b.out.String())
	}
	if got := b.read(b.p.Instance); got != record(strings.Join(old, ","), 4) {
		t.Errorf("the journals did not come back with the snapshot: %s", got)
	}
}

// A failed daemon-reload fails the rollback, and the units are still started.
func TestARollbackCollectsAFailedDaemonReload(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	b.run = &systest.FakeRunner{}
	b.u.S.Runner = b.run
	b.run.On("systemctl", "daemon-reload").Complains("Failed to reload daemon: Access denied\n").Exits(1)
	b.units("abox-opencode.service")
	if b.u.Rollback(dir) {
		t.Fatal("a rollback whose daemon-reload failed said it verified")
	}
	if want := "abox: warning: systemctl daemon-reload: Failed to reload daemon: Access denied\n"; !strings.Contains(b.err.String(), want) {
		t.Errorf("no %q in\n%s", want, b.err.String())
	}
	if calls := strings.Join(b.run.Calls(), "\n"); !strings.Contains(calls, "systemctl start abox-opencode.service") {
		t.Errorf("the units were not started:\n%s", calls)
	}
}

// readsFS records every path read through it.
type readsFS struct {
	sys.FS
	read []string
}

func (f *readsFS) ReadFile(path string) ([]byte, error) {
	f.read = append(f.read, path)
	return f.FS.ReadFile(path)
}

func (f *readsFS) Stat(path string) (os.FileInfo, error) {
	f.read = append(f.read, path)
	return f.FS.Stat(path)
}

func (f *readsFS) Lstat(path string) (os.FileInfo, error) {
	f.read = append(f.read, path)
	return f.FS.Lstat(path)
}

func (f *readsFS) ReadDir(path string) ([]os.DirEntry, error) {
	f.read = append(f.read, path)
	return f.FS.ReadDir(path)
}

// The snapshot and the rollback read the machine through the session's FS, never past it.
func TestTheRollbackReadsThroughTheSessionsFS(t *testing.T) {
	b := newUpgradeBox(t)
	b.units("abox-opencode.service")
	files := &readsFS{FS: b.u.S.FS}
	b.u.S.FS = files
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{box.AdminConfigPath(b.u.AdminHome), b.p.Systemd} {
		if !slices.Contains(files.read, want) {
			t.Errorf("the snapshot did not read %s through the session's FS; it read:\n%s", want, strings.Join(files.read, "\n"))
		}
	}
	files.read = nil
	if !b.u.Rollback(dir) {
		t.Fatalf("the rollback did not verify:\n%s", b.err.String())
	}
	for _, want := range []string{filepath.Join(dir, "snapshot.json"), filepath.Join(dir, "units"), filepath.Join(dir, "tree"),
		filepath.Join(dir, "admin-config.json"), b.p.Systemd} {
		if !slices.Contains(files.read, want) {
			t.Errorf("the rollback did not read %s through the session's FS; it read:\n%s", want, strings.Join(files.read, "\n"))
		}
	}
}
