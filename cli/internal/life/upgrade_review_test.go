package life

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The upgrade survives a closed terminal without making its children ignore SIGPIPE (an ignored signal is inherited
// across exec; a handled one is reset).
func TestSignalGuardLeavesChildrenTheirSIGPIPE(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	var log bytes.Buffer
	stop := guardSignals(&log)
	defer stop()
	out, err := exec.Command("bash", "-c", "yes | head -n 1 >/dev/null; echo ${PIPESTATUS[0]}").Output()
	if err != nil || strings.TrimSpace(string(out)) != "141" {
		t.Fatalf("a child's writer was not killed by SIGPIPE (status %q, %v): the guard leaked an ignored SIGPIPE", out, err)
	}
}

func TestSignalGuardSaysWhatItReceived(t *testing.T) {
	var mu syncBuffer
	stop := guardSignals(&mu)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(mu.String(), "hangup") {
		time.Sleep(10 * time.Millisecond)
	}
	if got := mu.String(); !strings.Contains(got, "abox: warning: received hangup") {
		t.Errorf("nothing said about the signal: %q", got)
	}
}

func TestTeeKeepsTheTerminalWhenTheLogFails(t *testing.T) {
	var term bytes.Buffer
	tee := &teeWriter{mu: &sync.Mutex{}, a: &term, b: failingWriter{}}
	n, err := tee.Write([]byte("line\n"))
	if err != nil || n != 5 || term.String() != "line\n" {
		t.Errorf("n %d, err %v, terminal %q", n, err, term.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestRestoredAdminConfigOwnerFallsBackToTheSnapshots(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	b.u.Test = false
	info, err := os.Stat(filepath.Join(b.root, "home/tester/.abox/config.json"))
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := b.u.adminOwner(info) // the fake runner has no getent: the lookup fails
	if uid != os.Getuid() || gid < 0 {
		t.Errorf("owner %d:%d, want the snapshot's (%d)", uid, gid, os.Getuid())
	}
}

func TestUpgradeRefusesARelativeAdminHome(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	for _, home := range []string{"", "relative/home"} {
		_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"admin":{"name":"tester","home":"`+home+`"}}`), 0o644)
		err := b.runUpgrade(src, false, handed)
		if err == nil || !strings.Contains(err.Error(), "admin home") {
			t.Errorf("home %q: %v", home, err)
		}
		if entries, _ := os.ReadDir(b.u.SnapshotRoot()); len(entries) != 0 {
			t.Errorf("home %q: a snapshot was taken", home)
		}
	}
}

func TestLinkedAdminConfigIsSnapshottedAndRestored(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	admin := filepath.Join(b.root, "home/tester/.abox/config.json")
	target := filepath.Join(b.root, "home/tester/dotfiles/abox.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"before":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(admin)
	if err := os.Symlink("../dotfiles/abox.json", admin); err != nil {
		t.Fatal(err)
	}
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "admin-config.json")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("the snapshot keeps the link, not the content: %v %v", fi, err)
	}
	_ = os.WriteFile(target, []byte(`{"migrated":true}`), 0o600)
	if !b.u.restoreAdminConfig(dir) {
		t.Fatalf("not restored:\n%s", b.err.String())
	}
	if fi, _ := os.Lstat(admin); fi == nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the admin's link was replaced by a file")
	}
	if got := b.read(target); got != `{"before":true}` {
		t.Errorf("the linked config was not restored: %q", got)
	}
}

// The state's mode, owner and time come from the one open file; a hard link is not kept.
func TestSnapshotStateRefusesAHardLink(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	state := filepath.Join(b.p.Home, ".local/state/abox/state.json")
	if err := os.Link(state, filepath.Join(b.p.Home, "other-name")); err != nil {
		t.Fatal(err)
	}
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "state.json")); err == nil {
		t.Error("a hard-linked state file was snapshotted")
	}
	if !strings.Contains(b.err.String(), "is a hard link") {
		t.Errorf("no warning: %q", b.err.String())
	}
}

// Root runs the source's bin/abox, installer and binary: a source anyone but root and the admin can change is
// refused.
func TestUpgradeRefusesASourceOthersCanChange(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	if err := os.Chmod(filepath.Join(src, "lib"), 0o777); err != nil {
		t.Fatal(err)
	}
	err := b.runUpgrade(src, true, handed)
	if err == nil || !strings.Contains(err.Error(), "writable by others") {
		t.Errorf("a world-writable source: %v", err)
	}
	_ = os.Chmod(filepath.Join(src, "lib"), 0o755)
	inHome := releaseTree(t, filepath.Join(b.p.Home, "workspace/abox"), "0.0.1-test", 1)
	err = b.runUpgrade(inHome, true, handed)
	if err == nil || !strings.Contains(err.Error(), "service account") {
		t.Errorf("a source in the service home: %v", err)
	}
	if len(*handed) != 0 {
		t.Errorf("handed over: %v", *handed)
	}
}

func TestChildPathHasNoEmptyEntry(t *testing.T) {
	b := newUpgradeBox(t)
	if err := os.MkdirAll(filepath.Join(b.p.Tree, "node/current/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.u.S.Getenv = env(nil)
	for _, kv := range b.u.childEnv() {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, entry := range strings.Split(p, ":") {
				if entry == "" {
					t.Errorf("an empty PATH entry: %q", p)
				}
			}
			if !strings.Contains(p, "/usr/bin") {
				t.Errorf("no system directories: %q", p)
			}
		}
	}
}

func TestDryRunRemovesTheTemporaryBuild(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	built := filepath.Join(t.TempDir(), "abox-binary.abc123")
	if err := os.MkdirAll(built, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(built, "abox_0.0.1-test_linux_amd64")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.u.S.Getenv = env(map[string]string{"ABOX_UPGRADE_HANDOVER": "1", "ABOX_TEST": "1", "ABOX_BINARY_BUILT": bin,
		"ABOX_BINARY_BUILT_PID": strconv.Itoa(os.Getpid())})
	if err := b.runUpgrade(src, true, handed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(built); err == nil {
		t.Error("the temporary build was left behind")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestSnapshotOfALinkedEtcKeepsItsContents(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	real := filepath.Join(b.root, "srv/abox-etc")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(b.p.Etc, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, b.p.Etc); err != nil {
		t.Fatal(err)
	}
	dir, err := b.u.CreateSnapshot("/src")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "etc")); err != nil || !fi.IsDir() {
		t.Fatalf("the snapshot's etc is not a copy: %v %v", fi, err)
	}
	if b.read(filepath.Join(dir, "etc/config.json")) != upgradeBoxConfig {
		t.Error("the snapshot's etc lost its contents")
	}
}

// The target's preflight is one step: its whole report (--verbose) the details, its counts the line, the rows a user acts
// on visible (what it would do only in a dry run); a failing one shows its failures, then its complaints.
func TestThePreflightIsOneStepWithItsReportInTheDetails(t *testing.T) {
	report := "\n== preflight (read-only)\n  [ok]   privileges — root\n  [warn] disk space — 2 GB free\n  [plan] port 8888 — free\n" +
		"\npreflight: 1 ok, 1 planned, 1 warning(s), 0 failure(s)\n"
	for _, dry := range []bool{true, false} {
		b := newUpgradeBox(t)
		src, handed := upgradeRun(t, b, 0)
		b.run.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, "--check") }).Prints(report)
		var shown, details bytes.Buffer
		b.u.S.Out = sys.Detailed(&shown, &details)
		if err := b.runUpgrade(src, dry, handed); err != nil {
			t.Fatal(err)
		}
		want := "✓ Preflight · 1 ok, 1 planned, 1 warning\n  [warn] disk space — 2 GB free\n"
		if dry {
			want += "  [plan] port 8888 — free\nupgrade plan\n"
		}
		if got := shown.String(); !strings.HasPrefix(got, want) || strings.Contains(got, "[ok]") || strings.Contains("\n"+got, "\n   ") {
			t.Errorf("dry %v: shown:\n%s", dry, got)
		}
		if !strings.Contains(details.String(), report) {
			t.Errorf("dry %v: the report is not the details:\n%s", dry, details.String())
		}
		for _, c := range b.run.Recorded() {
			if slices.Contains(c.Cmd.Args, "--check") && !slices.Contains(c.Cmd.Args, "--verbose") {
				t.Errorf("the preflight child is not asked its whole report: %v", c.Cmd.Args)
			}
		}
	}

	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	b.run.OnFirst(func(c sys.Cmd) bool { return slices.Contains(c.Args, "--check") }).Exits(1).
		Prints("  [ok]   privileges — root\n  [fail] commands — missing: sudo\n\npreflight: 1 ok, 0 planned, 0 warning(s), 1 failure(s)\n").
		Complains("abox: the preflight failed. Fix the failures above and run the install again\n")
	if err := b.runUpgrade(src, false, handed); err != ErrReported {
		t.Fatalf("%v", err)
	}
	if got := b.out.String(); !strings.Contains(got, "✗ Preflight · 1 ok, 1 failure\n  [fail] commands — missing: sudo\n") ||
		!strings.Contains(b.err.String(), "abox: the preflight failed.") ||
		!strings.HasSuffix(b.err.String(), "abox: the new release's preflight failed. Nothing was changed.\n") {
		t.Errorf("out %q\nerr %q", got, b.err.String())
	}
}

func TestPruneIgnoresDotEntries(t *testing.T) {
	b := newUpgradeBox(t)
	root := b.u.SnapshotRoot()
	for i, name := range []string{".partial", "a", "b", "c", "d"} {
		d := filepath.Join(root, name)
		_ = os.MkdirAll(d, 0o700)
		_ = os.WriteFile(filepath.Join(d, "snapshot.json"), []byte(`{"status":"ok"}`), 0o600)
		at := time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC)
		_ = os.Chtimes(d, at, at)
	}
	b.u.Prune()
	entries, _ := os.ReadDir(root)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != ".partial b c d" {
		t.Errorf("kept %v", names)
	}
}

func TestLatestLogReplacesAFile(t *testing.T) {
	b := newUpgradeBox(t)
	if err := os.MkdirAll(b.p.LogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.p.LogDir, "latest.log"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, name, err := b.u.startLog()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if target, err := os.Readlink(filepath.Join(b.p.LogDir, "latest.log")); err != nil || target != name {
		t.Errorf("latest.log: %q %v, want a link to %s", target, err, name)
	}
}

// a record that is null gets the edit (`null | .status = ...` is an object)
func TestSnapshotEditOfANullRecord(t *testing.T) {
	b := newUpgradeBox(t)
	dir := filepath.Join(b.u.SnapshotRoot(), "x")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte("null\n"), 0o600)
	b.u.SetStatus(dir, "failed")
	if got := b.read(filepath.Join(dir, "snapshot.json")); got != "{\n  \"status\": \"failed\",\n  \"finished_at\": \"2026-11-14T01:02:03Z\"\n}\n" {
		t.Errorf("%q", got)
	}
}

// a `web` that is not an object is not "off"
func TestStartLeavesAWebUITurnedOffAlone(t *testing.T) {
	for _, c := range []struct {
		web   string
		start bool
	}{{`{"enabled":false}`, false}, {`{"enabled":true}`, true}, {`"off"`, true}} {
		b := newUpgradeBox(t)
		b.units("abox-web.service")
		_ = os.WriteFile(filepath.Join(b.p.Systemd, "abox-web.service"), []byte("[Unit]\n"), 0o644)
		_ = os.WriteFile(b.p.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"web":`+c.web+`}`), 0o644)
		dir := filepath.Join(b.u.SnapshotRoot(), "s")
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte(`{"active_units":["abox-web.service"]}`), 0o600)
		b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
		b.u.start(dir)
		started := strings.Contains(strings.Join(b.run.Calls(), "\n"), "systemctl start abox-web.service")
		if started != c.start {
			t.Errorf("web %s: started %v", c.web, started)
		}
	}
}

// The upgrade's start of the core's units is recorded; a failed start records nothing.
func TestTheUpgradesStartRecordsTheCoreUnitsItStarts(t *testing.T) {
	b := newUpgradeBox(t)
	b.run.On("systemctl", "start", "abox-agentd.service").Exits(1)
	b.units()
	dir := filepath.Join(b.u.SnapshotRoot(), "s")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte(`{"active_units":[]}`), 0o600)
	b.u.S.Getenv = env(map[string]string{"ABOX_TEST": "1"})
	// a start that fails fails the step, the others tried first
	if err := b.u.start(dir); err == nil || err.Error() != "1 unit(s) did not start: systemctl start abox-agentd.service: exit 1" {
		t.Errorf("start: %v", err)
	}
	data := b.read(b.p.Instance)
	if !strings.Contains(data, `"abox-opencode.service": {`) || strings.Contains(data, `"abox-agentd.service": {`) {
		t.Errorf("the records:\n%s", data)
	}
}

// the children's environment: the admin, and the Node directory once on PATH
func TestChildEnvironment(t *testing.T) {
	b := newUpgradeBox(t)
	node := filepath.Join(b.p.Tree, "node/current/bin")
	_ = os.MkdirAll(node, 0o755)
	b.u.S.Getenv = env(map[string]string{"PATH": node + ":/usr/bin"})
	got := strings.Join(b.u.childEnv(), " ")
	if !strings.Contains(got, "ABOX_ADMIN_USER=") {
		t.Errorf("the environment: %s", got)
	}
	if strings.Contains(got, "PATH=") {
		t.Errorf("Node was put on PATH twice: %s", got)
	}
}

func TestRestoreUnitsEdges(t *testing.T) {
	b := newUpgradeBox(t)
	b.units()
	dir := filepath.Join(b.u.SnapshotRoot(), "s")
	_ = os.MkdirAll(filepath.Join(dir, "units"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte(`{}`), 0o600)
	_ = os.RemoveAll(b.p.Systemd)
	if !b.u.restoreUnits(dir) {
		t.Errorf("an empty backup over no systemd directory: %s", b.err.String())
	}
	if fi, err := os.Stat(b.p.Systemd); err != nil || !fi.IsDir() {
		t.Error("the systemd directory was not made")
	}
}

func TestAFailingRecordIsAWarning(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	b := newUpgradeBox(t)
	if err := os.Chmod(b.p.Etc, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(b.p.Etc, 0o755) }()
	b.u.recordUpgrade("/var/lib/abox/upgrades/x", "1.2.3-dev", "1.2.4")
	if !strings.Contains(b.err.String(), "abox: warning: could not record the upgrade in "+b.p.Instance) {
		t.Errorf("no warning: %q", b.err.String())
	}
}

// Group-writable is refused only when the service account is in that group; world-writable always.
func TestTrustedSourceGroupRule(t *testing.T) {
	dir := t.TempDir()
	src := releaseTree(t, filepath.Join(dir, "src"), "1.2.2", 1)
	for _, p := range []string{dir, src, filepath.Join(src, "lib"), filepath.Join(src, "bin")} {
		if err := os.Chmod(p, 0o775); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	_, gid, _ := sys.FileOwner(info)
	getenv := env(nil)
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, map[int]bool{gid + 4242: true}); err != nil {
		t.Errorf("a group-writable tree whose group the service account is not in: %v", err)
	}
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, map[int]bool{gid: true}); err == nil || !strings.Contains(err.Error(), "writable by") {
		t.Errorf("a tree the service account's group can write: %v", err)
	}
	if err := os.Chmod(filepath.Join(src, "lib"), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err == nil {
		t.Error("a world-writable directory of the tree passed")
	}
}

func TestServiceGroups(t *testing.T) {
	run := &systest.FakeRunner{}
	run.On("getent", "passwd", "abox").Prints("abox:x:999:996:abox-service-account:/home/abox:/usr/sbin/nologin\n")
	run.On("id", "-nG", "abox").Prints("abox docker\n")
	run.On("getent", "group", "abox").Prints("abox:x:996:\n")
	run.On("getent", "group", "docker").Prints("docker:x:990:abox\n")
	got := serviceGroups(context.Background(), run, "abox")
	if !got[996] || !got[990] || len(got) != 2 {
		t.Errorf("%v", got)
	}
}

type ctxRunner struct{ *systest.FakeRunner }

func (r ctxRunner) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	if err := ctx.Err(); err != nil {
		return sys.Result{}, err
	}
	return r.FakeRunner.Run(ctx, c)
}

// From the snapshot on the upgrade must not inherit the cancelled context, or the rollback's systemctl is refused.
func TestRollbackRunsAfterTheContextIsCancelled(t *testing.T) {
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.u.Ctx = ctx
	run := &systest.FakeRunner{}
	run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--check")
	run.On("bash", filepath.Join(src, "lib/install.sh"), "--source", src, "--admin-user", "tester", "--non-interactive").Responds(func(sys.Cmd) sys.Result {
		cancel() // Ctrl-C while the child installs: the framework's context goes, the child exits 130
		return sys.Result{ExitCode: 130}
	})
	run.On("systemctl", "is-active", "--quiet", "abox-opencode.service")
	run.On("systemctl", "is-enabled", "abox-opencode.service").Prints("enabled\n")
	run.On("systemctl", "is-active").Exits(3)
	run.On("systemctl", "is-enabled").Prints("disabled\n").Exits(1)
	run.On("systemctl")
	run.On("docker", "container", "inspect").Prints("false\n")
	b.run = run
	b.u.S.Runner = ctxRunner{run}
	if err := b.runUpgrade(src, false, handed); err != ErrReported {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(strings.Join(run.Calls(), "\n"), "systemctl start abox-opencode.service") {
		t.Errorf("the rollback started nothing after the cancel:\n%s", strings.Join(run.Calls(), "\n"))
	}
	if !strings.Contains(b.err.String(), "The upgrade failed. abox 1.2.3-dev is back as it was.") {
		t.Errorf("the rollback did not finish:\n%s%s", b.out.String(), b.err.String())
	}
}

// Root runs or installs everything of the tree, so the whole tree is checked, not a list: anything writable by others
// refuses it, and so does a link leading out of it; .git and node_modules are skipped.
func TestTrustedSourceWalksTheWholeTree(t *testing.T) {
	getenv := func(string) string { return "" }
	files := []string{"install.sh", "lib/bootstrap.sh", "VERSION", "cli/internal/life/install.go", "runner/package.json",
		"systemd/abox-web.service", "web/dist/index.html", "config/opencode/managed.json", "bin/abox",
		".git/objects/x", "runner/node_modules/pkg/index.js"}
	tree := func() string {
		src := t.TempDir()
		for _, f := range files {
			writeTestFile(t, filepath.Join(src, f), "x", 0o644)
		}
		return src
	}
	src := tree()
	if real, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err != nil {
		t.Fatalf("a clean tree was refused: %v", err)
	} else if want, _ := filepath.EvalSymlinks(src); real != want {
		t.Errorf("returned %s, want the real path %s", real, want)
	}
	for _, rel := range []string{"install.sh", "lib/bootstrap.sh", "VERSION", "cli", "cli/internal", "cli/internal/life/install.go",
		"runner", "runner/package.json", "systemd/abox-web.service", "web/dist", "config/opencode/managed.json", "bin/abox"} {
		src := tree()
		path := filepath.Join(src, rel)
		info, _ := os.Stat(path)
		if err := os.Chmod(path, info.Mode().Perm()|0o002); err != nil {
			t.Fatal(err)
		}
		if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err == nil || !strings.Contains(err.Error(), "writable by others") {
			t.Errorf("%s writable by others: %v", rel, err)
		}
	}
	for _, rel := range []string{".git/objects/x", "runner/node_modules/pkg/index.js", "runner/node_modules"} {
		src := tree()
		if err := os.Chmod(filepath.Join(src, rel), 0o777); err != nil {
			t.Fatal(err)
		}
		if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
	// node_modules and .git are skipped whatever they are, a link out of the tree too (a worktree's .git is a file)
	src = tree()
	if err := os.RemoveAll(filepath.Join(src, "runner", "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(src, "runner", "node_modules")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(src, ".git")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, ".git"), "gitdir: /elsewhere\n", 0o666)
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err != nil {
		t.Errorf("a linked node_modules, a .git file: %v", err)
	}
	src = tree()
	if err := os.Symlink("../VERSION", filepath.Join(src, "bin", "VERSION")); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err != nil {
		t.Errorf("a link inside the tree: %v", err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(src, "cli", "internal", "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if _, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", src, nil); err == nil || !strings.Contains(err.Error(), "leads out of the tree") {
		t.Errorf("a link out of the tree: %v", err)
	}
	src = tree()
	link := filepath.Join(t.TempDir(), "via")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if real, err := TrustedSource(sys.OSFS{}, getenv, "/home/abox", link, nil); err != nil || real == link {
		t.Errorf("through a link: %s %v", real, err)
	}
}
