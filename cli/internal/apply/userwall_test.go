package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// the agents' user manager's drop-in holds the wall of a unit of no harness (HarnessWall) and binds back
// the manager's own credentials folder; it is written once, recorded, and the harnesses' folders it hides are made
// first (a path missing when the manager starts is not hidden).
func TestTheUserManagersWall(t *testing.T) {
	w := newWorld(t, "{}\n")
	if err := os.MkdirAll(w.b.P.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo(t), "extensions"), CatalogDir(w.b.P.Tree)); err != nil {
		t.Fatal(err)
	}
	home := w.b.Agents().Home
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	path := UserWallDropIn(w.b.P, testAgentUID)
	if want := w.b.P.Systemd + "/user@" + testAgentUID + ".service.d/abox-wall.conf"; path != want {
		t.Fatalf("the drop-in: %s, want %s", path, want)
	}
	changed, err := w.b.WallUserManager()
	if err != nil || !changed {
		t.Fatalf("first write: %v %v", changed, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// root's, read by all, written by root alone
	for p, want := range map[string]os.FileMode{path: 0o644, filepath.Dir(path): 0o755} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", p, info, err, want)
		}
	}
	text := string(data)
	wall := HarnessWall(w.b.S.FS, w.b.P, home)
	if len(wall) < 3 {
		t.Fatalf("the wall: %v", wall)
	}
	// cron's and at's spool hidden too: a job they run is not under the manager
	want := strings.Join(wall, "\n") + "\nInaccessiblePaths=-" + w.b.P.Root + "/var/spool/cron" +
		"\nBindReadOnlyPaths=-" + w.b.P.Root + "/run/credentials/user@" + testAgentUID + ".service\n"
	if !strings.HasPrefix(text, "# ") || !strings.HasSuffix(text, "\n[Service]\n"+want) {
		t.Errorf("the drop-in:\n%s\nwant it to end with:\n[Service]\n%s", text, want)
	}
	for _, rel := range []string{".claude", ".config/opencode", ".local/share/abox/claude-code"} {
		if info, err := os.Stat(filepath.Join(home, rel)); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("~/%s not made first: %v %v", rel, info, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); err == nil {
		t.Errorf("a harness's file was made")
	}
	in, err := box.LoadInstance(w.b.S.FS, w.b.P.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if n := countFile(in, path); n != 1 {
		t.Errorf("recorded %d times", n)
	}

	if changed, err := w.b.WallUserManager(); err != nil || changed {
		t.Errorf("an unchanged drop-in was written again: %v %v", changed, err)
	}
	if in, _ := box.LoadInstance(w.b.S.FS, w.b.P.Instance); countFile(in, path) != 1 {
		t.Errorf("recorded twice")
	}
	if err := os.WriteFile(path, []byte("[Service]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := w.b.WallUserManager(); err != nil || !changed {
		t.Errorf("an edited drop-in was not written again: %v %v", changed, err)
	}

	// no agents' uid: nothing to wall
	delete(w.env, "ABOX_AGENT_UID_NUM")
	b := New(w.b.ctx(), w.b.S, w.b.P, false)
	b.LookupAccount = w.b.LookupAccount
	if changed, err := b.WallUserManager(); err != nil || changed {
		t.Errorf("no uid: %v %v", changed, err)
	}
}

// The folders the drop-in hides are made before it is written; when one cannot
// be made, nothing is written and the error names it (a path missing when the manager starts is not hidden, and the
// harness that makes it later would be seen by all the manager starts).
func TestTheUserManagersWallNeedsItsHiddenFolders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the folder's mode")
	}
	w := newWorld(t, "{}\n")
	if err := os.MkdirAll(w.b.P.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo(t), "extensions"), CatalogDir(w.b.P.Tree)); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(w.b.Agents().Home, ".config")
	if err := os.MkdirAll(w.b.Agents().Home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(config, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(config, 0o755) })
	changed, err := w.b.WallUserManager()
	if err == nil || changed || !strings.Contains(err.Error(), ".config/opencode") {
		t.Errorf("a hidden folder that cannot be made: %v %v, want an error naming .config/opencode", changed, err)
	}
	if _, err := os.Stat(UserWallDropIn(w.b.P, testAgentUID)); err == nil {
		t.Errorf("the drop-in was written without its hidden folders")
	}
}

func countFile(in *box.Instance, path string) int {
	n := 0
	for _, f := range in.Files {
		if f.Path == path {
			n++
		}
	}
	return n
}

// Only the drop-in a uid's user manager has, by its own name, is the wall's.
func TestIsUserWallDropIn(t *testing.T) {
	p := box.Paths{Systemd: "/r/etc/systemd/system"}
	for path, want := range map[string]bool{
		"/r/etc/systemd/system/user@1002.service.d/abox-wall.conf":   true,
		"/r/etc/systemd/system/user@.service.d/abox-wall.conf":       true,
		"/r/etc/systemd/system/user@1002.service.d/other.conf":       false,
		"/r/etc/systemd/system/sshd.service.d/abox-wall.conf":        false,
		"/r/etc/systemd/system/x/user@1002.service.d/abox-wall.conf": false,
		"/r/etc/systemd/system/user@1002.service.d":                  false,
		"/etc/systemd/system/user@1002.service.d/abox-wall.conf":     false,
		// another folder of the manager's
		"/r/etc/systemd/system/user@1002.service.wants/abox-wall.conf": false,
		"/r/etc/systemd/system/user@1002/abox-wall.conf":               false,
	} {
		if got := IsUserWallDropIn(p, path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}

// Whether the running manager has its drop-in's wall is systemd's to
// say, in one query: it lags when it runs and systemd lists no drop-in at the path, or when it entered its active state
// before the drop-in's last write (to the second). An answer that cannot
// say (a failed query, no state, no start time) is unknown, not walled; systemd's NeedDaemonReload is a lag too.
// A manager that does not run has no lag.
func TestTheUserManagerIsAsSystemdSays(t *testing.T) {
	root := t.TempDir()
	p := box.Paths{Systemd: filepath.Join(root, "etc", "systemd", "system")}
	path := UserWallDropIn(p, "1002")
	files := sys.OSFS{NoSync: true}
	run := &systest.FakeRunner{}
	var answer sys.Result
	run.On("systemctl").Responds(func(sys.Cmd) sys.Result { return answer })
	ask := func() UserManager { return AskUserManager(context.Background(), run, files, p, "1002") }
	if got := ask(); got.Unknown != "its drop-in cannot be read" || got.Active || got.Lag != "" || len(run.Calls()) != 0 {
		t.Errorf("no drop-in: %+v, asked %q", got, run.Calls())
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Service]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	written := time.Date(2026, 12, 13, 10, 0, 0, 700_000_000, time.UTC)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	listed := "/usr/lib/systemd/system/user@.service.d/10-login-barrier.conf " + path
	for _, c := range []struct {
		name, state, since, dropIns, reload string
		code                                int
		want                                UserManager
	}{
		{"started after", "active", "Sun 2026-12-13 10:00:01 UTC", listed, "no", 0, UserManager{Active: true}},
		{"the same second", "active", "Sun 2026-12-13 10:00:00 UTC", listed, "no", 0, UserManager{Active: true}},
		{"started before", "active", "Sun 2026-12-13 09:59:59 UTC", listed, "no", 0, UserManager{Active: true, Lag: "it started before its drop-in was written"}},
		{"not read", "active", "Sun 2026-12-13 10:00:01 UTC", "/usr/lib/systemd/system/user@.service.d/10-login-barrier.conf", "no", 0,
			UserManager{Active: true, Lag: "systemd has not read its drop-in"}},
		// a file of its name elsewhere is not abox's drop-in
		{"another file of its name", "active", "Sun 2026-12-13 10:00:01 UTC",
			"/usr/lib/systemd/system/user@.service.d/abox-wall.conf /run/systemd/system/user@1002.service.d/abox-wall.conf", "no", 0,
			UserManager{Active: true, Lag: "systemd has not read its drop-in"}},
		// its files changed since systemd read them: what it runs with is older than what is written
		{"needs a reload", "active", "Sun 2026-12-13 10:00:01 UTC", listed, "yes", 0, UserManager{Active: true, Lag: "systemd has not read its drop-in"}},
		{"reloading", "reloading", "Sun 2026-12-13 09:00:00 UTC", listed, "no", 0, UserManager{Active: true, Lag: "it started before its drop-in was written"}},
		{"not running", "inactive", "", "", "no", 0, UserManager{}},
		{"not running, needing a reload", "inactive", "", listed, "yes", 0, UserManager{}},
		{"no time", "active", "n/a", listed, "no", 0, UserManager{Active: true, Unknown: "systemd gave no start time"}},
		{"an empty time", "active", "", listed, "no", 0, UserManager{Active: true, Unknown: "systemd gave no start time"}},
		{"no state", "", "Sun 2026-12-13 09:00:00 UTC", listed, "no", 0, UserManager{Unknown: "systemd gave no state"}},
		{"systemctl fails", "active", "Sun 2026-12-13 09:00:00 UTC", listed, "no", 1, UserManager{Unknown: "systemd could not be asked"}},
	} {
		answer = sys.Result{Stdout: []byte("ActiveState=" + c.state + "\nDropInPaths=" + c.dropIns + "\nActiveEnterTimestamp=" + c.since +
			"\nNeedDaemonReload=" + c.reload + "\n"), ExitCode: c.code}
		if got := ask(); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	calls := run.Calls()
	if want := "systemctl show --timestamp=utc -p ActiveState -p ActiveEnterTimestamp -p DropInPaths -p NeedDaemonReload user@1002.service"; len(calls) == 0 || calls[0] != want {
		t.Errorf("asked %q, want %q", calls, want)
	}
}
