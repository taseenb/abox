package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type fakeExtPackages struct {
	have       map[string]bool
	fail       bool
	failOn     string // a package whose install fails (the others install)
	ensured    [][]string
	run        *systest.FakeRunner
	at         []int
	err        error
	made       func()
	aptRemoves bool
}

func (f *fakeExtPackages) Npm(pin hostpkg.NpmPin) ([]string, error) {
	return nil, errors.New("no npm in this test")
}

func (f *fakeExtPackages) InstalledSet(names ...string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		out[n] = f.installed(n)
	}
	return out
}

func (f *fakeExtPackages) installed(name string) bool {
	if f.aptRemoves && f.have[name] {
		for _, c := range f.run.Calls() {
			if words := strings.Fields(c); len(words) > 2 && words[0] == "apt-get" && words[1] == "remove" && slices.Contains(words, name) {
				return false
			}
		}
	}
	return f.have[name]
}

func (f *fakeExtPackages) Ensure(names ...string) (bool, error) {
	f.ensured = append(f.ensured, names)
	if f.run != nil {
		f.at = append(f.at, len(f.run.Calls()))
	}
	if f.err != nil {
		return false, f.err
	}
	if f.fail || (f.failOn != "" && slices.Contains(names, f.failOn)) {
		return false, nil
	}
	for _, n := range names {
		f.have[n] = true
	}
	if f.made != nil {
		f.made()
	}
	return true, nil
}

type extWorld struct {
	failBackup    bool // the backup hook fails (the data's service is down)
	emptyBackup   bool // the backup hook has nothing to back up
	backupTimeout time.Duration
	t             *testing.T
	run           *systest.FakeRunner
	p             box.Paths
	root          string
	home          string
	catalog       string
	env           map[string]string
	pkgs          *fakeExtPackages
	e             *Extensions
	out, err      bytes.Buffer
	aptAlso       []string
	backups       []string
	guests        string // docker ps's lines of the containers on the project's network that are not its own
	onAgents      func(sys.Cmd) sys.Result
	onSystemctl   func(sys.Cmd) sys.Result
	onHealth      func(sys.Cmd) sys.Result // a health URL's answer (the stub's output); 200 when nil
}

func newExtWorld(t *testing.T) *extWorld {
	t.Helper()
	return newExtWorldOn(t, sys.OSFS{NoSync: true})
}

func newExtWorldOn(t *testing.T, files sys.FS) *extWorld {
	t.Helper()
	root := t.TempDir()
	src, err := filepath.Abs("../ext/testdata")
	if err != nil {
		t.Fatal(err)
	}
	catalog := filepath.Join(t.TempDir(), "extensions")
	if err := sys.CopyTree(src, catalog); err != nil {
		t.Fatal(err)
	}
	w := &extWorld{t: t, run: &systest.FakeRunner{}, root: root, catalog: catalog, home: root + "/home/abox-agent",
		env:  map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "SECRET_KEY_MODE": "host", box.AgentUIDEnv: "1002"},
		pkgs: &fakeExtPackages{have: map[string]bool{}}}
	w.pkgs.run = w.run
	p, err := box.PathsFromEnv(func(k string) string { return w.env[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	for _, d := range []string{p.Etc, p.Systemd, w.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.run.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		if err := os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600); err != nil {
			t.Error(err)
		}
		return sys.Result{}
	})
	// systemd 255: no PrivatePIDs= (ext.PrivatePIDsSince), so the units are those of a box without it
	w.run.On("systemctl", "--version").Prints("systemd 255 (255.4-1ubuntu8)\n")
	w.run.On("systemctl").Responds(func(c sys.Cmd) sys.Result {
		if w.onSystemctl != nil {
			return w.onSystemctl(c)
		}
		return sys.Result{}
	})
	w.run.On("env").Responds(func(c sys.Cmd) sys.Result {
		if w.onAgents != nil {
			return w.onAgents(c)
		}
		return sys.Result{}
	})
	// health wait requests: answered at once unless a test says otherwise
	w.run.OnCmd(func(c sys.Cmd) bool {
		return c.Name == sys.StubHTTPProgram && len(c.Args) > 1 && strings.HasSuffix(c.Args[1], "/health")
	}).Responds(func(c sys.Cmd) sys.Result {
		if w.onHealth != nil {
			return w.onHealth(c)
		}
		return sys.Result{Stdout: []byte("200\nok\n")}
	})
	w.run.On("apt-get", "remove")
	w.run.On("apt-get", "-s", "remove").Responds(func(c sys.Cmd) sys.Result {
		var out strings.Builder
		for _, n := range append(slices.Clone(c.Args[2:]), w.aptAlso...) {
			fmt.Fprintf(&out, "Remv %s [1.0]\n", n)
		}
		return sys.Result{Stdout: []byte(out.String())}
	})
	unwrapHooks(w.run, catalog)
	hooks := filepath.Join(catalog, "ext-test", "hooks")
	w.run.On(filepath.Join(hooks, "backup")).Responds(func(c sys.Cmd) sys.Result {
		w.backups = append(w.backups, strings.Join(c.Args, " "))
		w.backupTimeout = c.Timeout
		if w.failBackup {
			return sys.Result{ExitCode: 4}
		}
		if !w.emptyBackup {
			fillDump(c)
		}
		return sys.Result{}
	})
	s := sys.Session{FS: files, Runner: w.run, Getenv: func(k string) string { return w.env[k] }, Out: &w.out, Err: &w.err,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }, HTTP: sys.StubViaRunner{}}
	initInstance(t, s, p, "tester", root+"/home/tester")
	b := apply.New(context.Background(), s, p, false)
	b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	w.e = &Extensions{Ctx: context.Background(), S: s, P: p, B: b, Pkgs: w.pkgs, Dir: catalog, Sleep: func(time.Duration) {}}
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	return w
}

func (w *extWorld) desired(config string) ext.Desired {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(config))
	if err != nil {
		w.t.Fatal(err)
	}
	d, problems := ext.DesiredOf(w.e.Cat, box.ConfigFrom(doc))
	if problems != nil {
		w.t.Fatalf("problems: %q", problems)
	}
	return d
}

func (w *extWorld) state() ext.State {
	w.t.Helper()
	s, err := w.e.State()
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *extWorld) manifest() *box.Instance {
	w.t.Helper()
	in, err := box.LoadInstance(sys.OSFS{}, w.p.Instance)
	if err != nil {
		w.t.Fatal(err)
	}
	return in
}

func (w *extWorld) recorded(kind, field string) []string {
	var out []string
	data, err := os.ReadFile(w.p.Instance)
	if err != nil {
		w.t.Fatal(err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		w.t.Fatal(err)
	}
	items, _ := box.FieldOf(doc, kind).([]any)
	for _, it := range items {
		if v, ok := it.(string); ok && field == "" {
			out = append(out, v)
		} else if v, ok := box.FieldOf(it, field).(string); ok {
			out = append(out, v)
		}
	}
	return out
}

func (w *extWorld) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatalf("%v\n%s", err, w.text())
	}
	return string(data)
}

func (w *extWorld) text() string {
	return strings.ReplaceAll(w.out.String()+"--\n"+w.err.String(), w.root, "<ROOT>")
}

func (w *extWorld) mustApply(d ext.Desired) {
	w.t.Helper()
	if err := w.e.Apply(d); err != nil {
		w.t.Fatalf("apply: %v\n%s", err, w.text())
	}
}

const extTestConfig = `{"extensions": {"ext-test": {"greeting": "hi", "ports": {"api": 18080}}}}`

func TestAnExtensionInstallsAndASecondApplyDoesNothing(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionInstall || changes[0].ID != "ext-test" {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)

	if got, want := w.read(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")), "greeting=hi\napi=18080\nhome="+w.home+"\n"; got != want {
		t.Errorf("rendered file %q, want %q", got, want)
	}
	agentFile := filepath.Join(w.home, ".config/ext-test/agent.json")
	if info, err := os.Lstat(agentFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the agents' file: %v %v", info, err)
	}
	for _, u := range []string{"abox-ext-test.service", "abox-ext-test-worker.service"} {
		if _, err := os.Stat(filepath.Join(w.p.Systemd, u)); err != nil {
			t.Errorf("unit %s: %v", u, err)
		}
	}
	if _, err := os.Stat(filepath.Join(w.home, ".config/systemd/user/ext-test-agent.service")); err != nil {
		t.Errorf("user unit: %v", err)
	}
	for _, c := range []string{"ext_test_secret", "ext_test_db"} {
		if !w.e.B.Store.Has(c) {
			t.Errorf("credential %s not sealed", c)
		}
	}
	calls := w.run.Calls()
	for _, want := range []string{"systemctl daemon-reload", "systemctl enable abox-ext-test.service", "systemctl restart abox-ext-test.service",
		"systemctl enable abox-ext-test-worker.service", "systemctl restart abox-ext-test-worker.service"} {
		if !slices.Contains(calls, want) {
			t.Errorf("missing call %q in %q", want, calls)
		}
	}
	if !w.run.Called("systemctl --user enable ext-test-agent.service") || !w.run.Called("systemctl --user restart ext-test-agent.service") {
		t.Errorf("the user unit was not enabled and started: %q", calls)
	}

	inst := w.state()["ext-test"]
	if inst.Status != ext.StatusInstalled || inst.Version != "1.0.0" || inst.OptionsHash != ext.Hash(d["ext-test"]) {
		t.Errorf("record: %+v", inst)
	}
	digest, err := ext.TreeDigest(w.e.S.FS, filepath.Join(w.catalog, "ext-test"))
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := inst.RecordedManifest()
	if inst.V != ext.RecordVersion || inst.Origin != ext.OriginAbox || inst.Digest != digest || err != nil || recorded.ID != "ext-test" ||
		len(recorded.Files) != 2 {
		t.Errorf("record v2: %+v (%v)", inst, err)
	}
	r := inst.All()
	if !slices.Equal(r.Files, []string{"/etc/abox/ext/ext-test/ext-test.conf", "~/.config/ext-test/agent.json"}) ||
		!slices.Equal(r.Units, []string{"abox-ext-test-echo.service", "abox-ext-test-trigger-1.socket", "abox-ext-test-worker.service", "abox-ext-test.service"}) ||
		!slices.Equal(r.UserUnits, []string{"ext-test-agent.service"}) ||
		!slices.Equal(r.Credentials, []string{"ext_test_db", "ext_test_secret"}) ||
		!slices.Equal(r.Dirs, []string{"~/.config/ext-test"}) ||
		!slices.Equal(r.Packages, []ext.Package{{Name: "ext-test-pkg", Provenance: "created"}}) {
		t.Errorf("resources: %+v", r)
	}
	if r.Agents == nil || !slices.Equal(r.Agents.Path, []string{w.p.Tree + "/tools/ext-test"}) ||
		r.Agents.Env["EXT_TEST_HOME"] != w.home+"/.config/ext-test" || r.Agents.Env["EXT_TEST_LEVEL"] != "low" {
		t.Errorf("agents: %+v", r.Agents)
	}
	if files := w.recorded("files", "path"); !slices.Contains(files, filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")) {
		t.Errorf("files record: %q", files)
	}
	if units := w.recorded("units", ""); !slices.Contains(units, "abox-ext-test-worker.service") {
		t.Errorf("units record: %q", units)
	}

	sum := w.read(filepath.Join(w.p.Etc, SummaryFile))
	for _, want := range []string{`"greeting": "hi"`, `"prepare": [`, `"ext-test prepare"`, `"EXT_TEST_LEVEL": "low"`, `"notice": "The test service's costs are not included."`} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary lacks %s:\n%s", want, sum)
		}
	}

	before := len(w.run.Calls())
	conf, _ := os.Stat(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf"))
	changes, err = w.e.Plan(d)
	if err != nil || len(changes) != 0 {
		t.Fatalf("second plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if after := w.run.Calls()[before:]; len(after) != 0 {
		t.Errorf("the second apply ran %q", after)
	}
	if again, _ := os.Stat(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")); !again.ModTime().Equal(conf.ModTime()) {
		t.Errorf("the second apply rewrote the file")
	}
}

func TestAMissingResourceIsAnUpdate(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	w.mustApply(d)
	if err := os.Remove(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")); err != nil {
		t.Fatal(err)
	}
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate ||
		!slices.Contains(changes[0].Lines, "+ file /etc/abox/ext/ext-test/ext-test.conf (missing)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(d)
	if _, err := os.Stat(filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")); err != nil {
		t.Errorf("not put back: %v", err)
	}
}

func TestAFailedApplyMarksTheExtensionFailedAndTheNextApplyResumes(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	w.pkgs.fail = true
	err := w.e.Apply(d)
	if err == nil || !strings.Contains(err.Error(), "could not install the packages ext-test-pkg") {
		t.Fatalf("apply: %v", err)
	}
	inst := w.state()["ext-test"]
	if inst.Status != ext.StatusFailed || len(inst.All().Files) != 2 {
		t.Errorf("record after the failure: %+v", inst)
	}
	// the summary is written for what converged; the failed extension had no entry, so it has none
	if data, err := os.ReadFile(filepath.Join(w.p.Etc, SummaryFile)); err == nil && strings.Contains(string(data), `"ext-test"`) {
		t.Errorf("the summary names the failed extension: %s", data)
	}
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate || !strings.Contains(changes[0].Why, "the last apply failed") {
		t.Fatalf("plan after the failure: %+v %v", changes, err)
	}
	w.pkgs.fail = false
	w.mustApply(d)
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusInstalled {
		t.Errorf("record after the resume: %+v", inst)
	}
	if got := w.state()["ext-test"].All().Packages; !slices.Equal(got, []ext.Package{{Name: "ext-test-pkg", Provenance: "created"}}) {
		t.Errorf("packages: %+v", got)
	}
}

func TestAPackageFailureStopsTheApply(t *testing.T) {
	w := newExtWorld(t)
	w.pkgs.fail = true
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), "could not install the packages ext-test-pkg") {
		t.Fatalf("apply: %v", err)
	}
	// packages are journaled ahead of apt: what a failed apt made is the extension's, and undoing it is safe
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusFailed || len(inst.All().Files) != 2 ||
		!slices.Equal(inst.All().Packages, []ext.Package{{Name: "ext-test-pkg", Provenance: "created"}}) || len(inst.All().UserUnits) != 0 {
		t.Errorf("record: %+v", inst)
	}
}

// The units are in place first, then the packages, then the units start.
func TestThePackagesComeBeforeTheUnitsStart(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	calls := w.run.Calls()
	start := slices.Index(calls, "systemctl restart abox-ext-test.service")
	if start < 0 || len(w.pkgs.at) != 1 || w.pkgs.at[0] > start {
		t.Fatalf("packages after %v commands, the service started at %d: %q", w.pkgs.at, start, calls)
	}
	if reload := slices.Index(calls, "systemctl daemon-reload"); reload < 0 || reload > w.pkgs.at[0] {
		t.Errorf("the units were not in place before the packages: %q", calls)
	}
}

func TestThePackagesAndTheirRemovalWaitForAnotherApt(t *testing.T) {
	w := newExtWorld(t)
	busy, slept := 2, 0
	w.e.AptBusy = func() (sys.AptHolder, bool) {
		busy--
		return sys.AptHolder{Lock: "/var/lib/dpkg/lock-frontend", Pid: 4242, Name: "unattended-upgr"}, busy >= 0
	}
	w.e.Sleep = func(time.Duration) { slept++ }
	w.mustApply(w.desired(extTestConfig))
	if !strings.Contains(w.out.String(), "waiting for apt or dpkg to finish") || !strings.Contains(w.out.String(), "apt and dpkg are done") || slept != 2 {
		t.Errorf("slept %d, output:\n%s", slept, w.text())
	}
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusInstalled {
		t.Errorf("record: %+v", inst)
	}
	busy, slept = 1, 0
	w.out.Reset()
	w.mustApply(ext.Desired{})
	if slept != 1 || !strings.Contains(w.out.String(), "waiting for apt or dpkg to finish (") || !w.run.Called("apt-get remove -y ext-test-pkg") {
		t.Errorf("the removal slept %d, calls %q:\n%s", slept, w.run.Calls(), w.text())
	}
}

// Ctrl-C during the packages: apt runs to its end, nothing after starts or is recorded (the packages are, ahead of apt).
func TestAnInterruptDuringThePackagesLeavesNothingHalfRecorded(t *testing.T) {
	w := newExtWorld(t)
	stop, cancel := context.WithCancel(context.Background())
	w.e.Stop = stop
	w.pkgs.err = sys.ErrInterrupted
	cancel()
	err := w.e.Apply(w.desired(extTestConfig))
	if !errors.Is(err, sys.ErrInterrupted) {
		t.Fatalf("apply: %v", err)
	}
	inst := w.state()["ext-test"]
	if inst.Status != ext.StatusFailed || len(inst.All().Packages) != 1 || len(inst.All().UserUnits) != 0 || inst.All().Agents != nil {
		t.Errorf("record: %+v", inst)
	}
	w.e.Stop, w.pkgs.err = nil, nil
	w.mustApply(w.desired(extTestConfig))
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusInstalled || len(inst.All().Packages) != 1 {
		t.Errorf("record after the resume: %+v", inst)
	}
}

func TestRemoveKeepsTheDataAndPurgeDeletesIt(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
	filesBefore := w.recorded("files", "path")

	changes, err := w.e.Plan(ext.Desired{})
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionRemove {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(ext.Desired{})
	finals := filepath.Join(w.root, "var/backups/abox/ext-test")
	if len(w.backups) != 1 || !strings.HasPrefix(w.backups[0], finals+"/.staging-") {
		t.Errorf("final backup %q, want one into %s", w.backups, finals)
	}
	if a, err := backup.Open(filepath.Join(finals, "final-20260102T030405Z.tar.gz")); err != nil || a.Manifest.Parts[0].Name != "ext/ext-test" {
		t.Errorf("the final archive: %v", err)
	}
	// the final backup runs while the service is still up (pg_dump needs its database), then the units stop
	calls := w.run.Calls()
	backupAt := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, filepath.Join(w.catalog, "ext-test/hooks/backup")) })
	stopAt := slices.IndexFunc(calls, func(c string) bool {
		return strings.Contains(c, "disable") && strings.HasSuffix(c, " abox-ext-test.service")
	})
	if backupAt < 0 || stopAt < 0 || backupAt > stopAt {
		t.Errorf("the backup (%d) must run before the service stops (%d): %q", backupAt, stopAt, calls)
	}
	// its remnant keeps what a purge deletes and what stays, nothing a removal undoes
	if _, installed := w.state()["ext-test"]; installed {
		t.Errorf("the extension is still recorded: %s", w.read(w.p.Instance))
	}
	if j := w.kept()["ext-test"].Journal; slices.ContainsFunc(j, func(e ext.Entry) bool { return e.Undo == ext.UndoRemove }) ||
		!j.Has(ext.KindDataDir, "/var/lib/ext-test") || !j.Has(ext.KindCredential, "ext_test_db") || !j.Has(ext.KindDir, "~/.config/ext-test") {
		t.Errorf("the remnant: %+v", j)
	}
	for _, p := range []string{filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf"), filepath.Join(w.home, ".config/ext-test/agent.json"),
		filepath.Join(w.p.Systemd, "abox-ext-test.service"), filepath.Join(w.p.Systemd, "abox-ext-test-worker.service"),
		filepath.Join(w.home, ".config/systemd/user/ext-test-agent.service"), filepath.Join(w.p.Etc, SummaryFile)} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("still there: %s", p)
		}
	}
	files := w.recorded("files", "path")
	if slices.Contains(files, filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")) || len(files) != len(filesBefore)-1 {
		t.Errorf("files record %q (before %q)", files, filesBefore)
	}
	for _, kind := range [][2]string{{"units", ""}, {"packages", "name"}} {
		for _, v := range w.recorded(kind[0], kind[1]) {
			if strings.Contains(v, "ext-test") {
				t.Errorf("%s still records %s", kind[0], v)
			}
		}
	}
	if !w.run.Called("apt-get remove -y ext-test-pkg") {
		t.Errorf("the created package was not removed: %q", w.run.Calls())
	}
	if w.e.B.Store.Has("ext_test_secret") || !w.e.B.Store.Has("ext_test_db") {
		t.Errorf("credentials: the plain one must go, the one kept with the data must stay")
	}
	if _, err := os.Stat(filepath.Join(data, "db")); err != nil {
		t.Errorf("the data went: %v", err)
	}
	if !strings.Contains(w.out.String(), "kept the data of ext-test") {
		t.Errorf("output:\n%s", w.text())
	}

	if err := os.MkdirAll(finals, 0o700); err != nil {
		t.Fatal(err)
	}
	delete(w.pkgs.have, "ext-test-pkg")
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("purge: %v\n%s", err, w.text())
	}
	for _, p := range []string{data, filepath.Join(w.root, "var/backups/abox/ext-test")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("purge left %s", p)
		}
	}
	if w.e.B.Store.Has("ext_test_db") {
		t.Errorf("purge left the credential kept with the data")
	}
	if secrets := w.recorded("secrets", "name"); slices.Contains(secrets, "ext_test_db") {
		t.Errorf("secrets record: %q", secrets)
	}
}

func TestAPreexistingPackageStaysOnRemoval(t *testing.T) {
	w := newExtWorld(t)
	w.pkgs.have["ext-test-pkg"] = true
	w.mustApply(w.desired(extTestConfig))
	if got := w.state()["ext-test"].All().Packages; !slices.Equal(got, []ext.Package{{Name: "ext-test-pkg", Provenance: "pre-existing"}}) {
		t.Errorf("packages: %+v", got)
	}
	w.mustApply(ext.Desired{})
	if w.run.Called("apt-get remove") {
		t.Errorf("a package that was there was removed: %q", w.run.Calls())
	}
}

func TestARequiredExtensionIsRemovedOnlyAfterItsDependents(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(`{"extensions": {"ext-test": {}, "ext-dep": {}}}`))
	if err := w.e.Remove("ext-test", false); err == nil || !strings.Contains(err.Error(), "required by ext-dep") {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := w.state()["ext-test"]; !ok {
		t.Fatal("removed anyway")
	}
	changes, err := w.e.Plan(ext.Desired{})
	if err != nil || len(changes) != 2 || changes[0].ID != "ext-dep" || changes[1].ID != "ext-test" {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	w.mustApply(ext.Desired{})
	if len(w.state()) != 0 {
		t.Errorf("state: %+v", w.state())
	}
}

func TestTheAgentsFilesFollowNoLink(t *testing.T) {
	w := newExtWorld(t)
	outside := filepath.Join(w.root, "elsewhere")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.home, ".config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w.home, ".config/ext-test")); err != nil {
		t.Fatal(err)
	}
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("apply: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("written through the link: %v", entries)
	}
}

func TestPlaceholdersWithoutAValueAreAnError(t *testing.T) {
	v := placeholders{options: map[string]any{"a": "x"}, home: "/h"}
	if out, err := v.render("{{options.a}} {{agents.home}}"); err != nil || out != "x /h" {
		t.Errorf("%q %v", out, err)
	}
	for _, text := range []string{"{{options.b}}", "{{agents.uid}}", "{{nothing}}"} {
		if _, err := v.render(text); err == nil || !strings.Contains(err.Error(), "has no value") {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestDesiredOfNamesTheProblems(t *testing.T) {
	w := newExtWorld(t)
	for config, want := range map[string]string{
		`{"extensions": []}`:                             "extensions must be an object",
		`{"extensions": {"nope": {}}}`:                   "extensions.nope: no such extension. The catalog has ext-dep, ext-test",
		`{"extensions": {"ext-dep": {}}}`:                "ext-test",
		`{"extensions": {"ext-test": {"level": "mid"}}}`: "extensions.ext-test.level",
	} {
		doc, err := box.ParseDoc([]byte(config))
		if err != nil {
			t.Fatal(err)
		}
		_, problems := ext.DesiredOf(w.e.Cat, box.ConfigFrom(doc))
		if !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("%s: %q, want %q", config, problems, want)
		}
	}
	if d, problems := ext.DesiredOf(w.e.Cat, box.ConfigFrom(nil)); problems != nil || len(d) != 0 {
		t.Errorf("no configuration: %v %q", d, problems)
	}
}

func TestConvergeWithoutExtensionsDoesNothingAtAll(t *testing.T) {
	w := newExtWorld(t)
	doc, _ := box.ParseDoc([]byte(`{"schema_version": 2}`))
	before, _ := os.ReadFile(w.p.Instance)
	if err := w.e.Converge(box.ConfigFrom(doc)); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(w.p.Instance)
	if len(w.run.Calls()) != 0 || w.out.Len() != 0 || w.err.Len() != 0 || !bytes.Equal(before, after) {
		t.Errorf("calls %q, output:\n%s", w.run.Calls(), w.text())
	}
	if _, err := os.Lstat(filepath.Join(w.p.Etc, SummaryFile)); err == nil {
		t.Error("a summary without extensions")
	}
	if changes, errs := w.e.PlanChanges(box.ConfigFrom(doc)); changes != nil || errs != nil {
		t.Errorf("a plan without extensions: %+v %q", changes, errs)
	}
}

func TestThePlanAndConvergeFollowTheConfiguration(t *testing.T) {
	w := newExtWorld(t)
	doc, _ := box.ParseDoc([]byte(extTestConfig))
	changes, errs := w.e.PlanChanges(box.ConfigFrom(doc))
	if errs != nil {
		t.Fatalf("plan: %q", errs)
	}
	ext.Write(changes, func(line string) { fmt.Fprintln(&w.out, strings.TrimRight(line, " ")) })
	want := "   extensions:\n    + install ext-test 1.0.0\n      + package ext-test-pkg\n"
	if !strings.HasPrefix(w.out.String(), want) {
		t.Errorf("plan:\n%s\nwant it to start with:\n%s", w.out.String(), want)
	}
	w.out.Reset()
	if err := w.e.Converge(box.ConfigFrom(doc)); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusInstalled {
		t.Errorf("record: %+v", inst)
	}
	bad, _ := box.ParseDoc([]byte(`{"extensions": {"nope": {}}}`))
	w.err.Reset()
	if err := w.e.Converge(box.ConfigFrom(bad)); !errors.Is(err, apply.ErrSaid) || !strings.Contains(w.err.String(), "ERROR: extensions.nope: no such extension") {
		t.Errorf("%v\n%s", err, w.text())
	}
}

func TestApplyWaitsForTheApplyLockButApplyLockedRunsUnderIt(t *testing.T) {
	w := newExtWorld(t)
	held, err := sys.AcquireApplyLock(context.Background(), w.p.Etc, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	old := ApplyLockWait
	ApplyLockWait = 300 * time.Millisecond
	defer func() { ApplyLockWait = old }()
	err = Apply(context.Background(), w.e.B, filepath.Join(w.root, "config.json"), false)
	if err == nil || !strings.Contains(err.Error(), "is changing this box") {
		t.Fatalf("apply under another's lock: %v", err)
	}
	if len(w.run.Calls()) != 0 {
		t.Errorf("ran %q", w.run.Calls())
	}
	// ApplyLocked is for a caller that holds the lock already: it never waits on it
	err = ApplyLocked(context.Background(), w.e.B, filepath.Join(w.root, "config.json"))
	if err != nil && strings.Contains(err.Error(), "is changing this box") {
		t.Fatalf("ApplyLocked waited for the lock its caller holds: %v", err)
	}
}

// A step failing after a signal fails as the interrupt.
func TestAFailureAfterTheSignalIsTheInterrupt(t *testing.T) {
	w := newExtWorld(t)
	stop, cancel := context.WithCancel(context.Background())
	w.e.Stop = stop
	w.onAgents = func(sys.Cmd) sys.Result {
		cancel() // the signal came during the packages: the user units' systemctl --user is refused
		return sys.Result{ExitCode: 1}
	}
	err := w.e.Apply(w.desired(extTestConfig))
	if !errors.Is(err, sys.ErrInterrupted) {
		t.Fatalf("apply: %v", err)
	}
	if !strings.Contains(w.err.String(), "the change to extension ext-test was interrupted. Run sudo abox config sync to finish it") {
		t.Errorf("output:\n%s", w.text())
	}
	if inst := w.state()["ext-test"]; inst.Status != ext.StatusFailed {
		t.Errorf("record: %+v", inst)
	}
}

// Under an upgrade each convergence is recorded before its first step; without the snapshot directory none starts.
func TestAnUpgradeRecordsWhichConvergenceStarted(t *testing.T) {
	w := newExtWorld(t)
	d := w.desired(extTestConfig)
	snap := filepath.Join(w.root, "snapshot")
	if err := os.MkdirAll(snap, 0o700); err != nil {
		t.Fatal(err)
	}
	w.env[UpgradeSnapshotEnv] = snap
	w.pkgs.fail = true
	if err := w.e.Apply(d); err == nil {
		t.Fatal("the failing packages did not fail the apply")
	}
	if got := ConvergeStarted(sys.OSFS{NoSync: true}, snap); !slices.Equal(got, []string{"ext-test"}) {
		t.Errorf("recorded after a failed convergence: %q", got)
	}
	w.pkgs.fail = false
	w.mustApply(d)
	w.mustApply(d)
	if got := w.read(filepath.Join(snap, ConvergeStartedFile)); got != "ext-test\n" {
		t.Errorf("the record: %q", got)
	}
	if st, _ := os.Stat(filepath.Join(snap, ConvergeStartedFile)); st == nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the record's mode: %v", st)
	}

	w = newExtWorld(t)
	w.env[UpgradeSnapshotEnv] = filepath.Join(w.root, "gone")
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), "is missing, so the extensions were not changed") {
		t.Fatalf("apply without the snapshot directory: %v", err)
	}
	if _, there := w.state()["ext-test"]; there {
		t.Error("the convergence started without its record")
	}

	w = newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	if ConvergeStarted(sys.OSFS{NoSync: true}, w.root) != nil {
		t.Error("a record outside an upgrade")
	}
}

// Purging what was on the box before abox keeps its data outside the agents' home.
func TestPurgeKeepsTheDataOfWhatWasThereBefore(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", bothData)
	w.pkgs.have["ext-test-pkg"] = true // installed before abox
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	agentsData := filepath.Join(w.home, ".local/share/ext-test")
	for _, d := range []string{data, agentsData} {
		writeTestFile(t, filepath.Join(d, "db"), "rows", 0o600)
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("purge: %v\n%s", err, w.text())
	}
	if _, err := os.Stat(filepath.Join(data, "db")); err != nil {
		t.Errorf("the data of what was there before went: %v", err)
	}
	if _, err := os.Lstat(agentsData); err == nil {
		t.Error("the agents' own data stayed")
	}
	if !strings.Contains(w.out.String(), "kept /var/lib/ext-test: what ext-test uses was on this box before abox") {
		t.Errorf("output:\n%s", w.text())
	}
	if w.run.Called("apt-get remove -y ext-test-pkg") {
		t.Error("a package that was there before was removed")
	}
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "db")); err != nil {
		t.Errorf("a second purge deleted it: %v", err)
	}
}

// A package's data folder outside the namespace: the purge deletes it when abox installed the package, keeps it when
// the package predates abox.
func TestAPurgeKeepsAPackagesDataFolderOnlyWhenThePackageWasThereBefore(t *testing.T) {
	for _, before := range []bool{false, true} {
		w := newExtWorld(t)
		w.edit("ext-test", func(m map[string]any) {
			object(m, "packages")["apt"] = []any{"ext-test-pkg", "ext-test-db.io"}
			object(m, "data")["dirs"] = append(object(m, "data")["dirs"].([]any), "/var/lib/ext-test-db")
		})
		w.pkgs.have["ext-test-db.io"] = before
		w.mustApply(w.desired(extTestConfig))
		data := filepath.Join(w.root, "var/lib/ext-test-db")
		writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
		if !before {
			delete(w.pkgs.have, "ext-test-db.io")
			delete(w.pkgs.have, "ext-test-pkg")
		}
		if err := w.e.Remove("ext-test", true); err != nil {
			t.Fatalf("purge: %v\n%s", err, w.text())
		}
		if _, err := os.Lstat(data); (err == nil) != before {
			t.Errorf("the package there before %v: the data folder there after the purge: %v", before, err == nil)
		}
	}
}

// A final backup that cannot run is said and the removal goes on, so the extension does not block later applies.
func TestARemovalGoesOnWhenItsFinalBackupFails(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
	w.failBackup = true
	w.mustApply(ext.Desired{})
	if state, err := w.e.State(); err != nil || len(state) != 0 {
		t.Fatalf("the extension is still recorded: %v %v", state, err)
	}
	if _, err := os.Stat(filepath.Join(data, "db")); err != nil {
		t.Errorf("the data went: %v", err)
	}
	if !strings.Contains(w.err.String()+w.out.String(), "the final backup of ext-test failed") {
		t.Errorf("not said:\n%s", w.text())
	}
}

// When a removal fails after another succeeded, the runtime summary loses the extension that is gone.
func TestTheSummaryLosesARemovedExtensionWhenALaterChangeFails(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(`{"extensions": {"ext-test": {}, "ext-dep": {}}}`))
	read := func() Summary {
		var sum Summary
		data, err := os.ReadFile(filepath.Join(w.p.Etc, SummaryFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &sum); err != nil {
			t.Fatal(err)
		}
		return sum
	}
	if sum := read(); len(sum.Extensions) != 2 {
		t.Fatalf("%+v", sum)
	}
	w.e.S.FS = failingFS{FS: w.e.S.FS, fail: filepath.Join(w.p.Etc, "ext/ext-test/ext-test.conf")}
	if err := w.e.Apply(ext.Desired{}); err == nil {
		t.Fatal("the failing removal was not said")
	}
	sum := read()
	if _, ok := sum.Extensions["ext-dep"]; ok {
		t.Errorf("the removed extension is still in the summary: %+v", sum)
	}
	if _, ok := sum.Extensions["ext-test"]; !ok {
		t.Errorf("the extension whose removal failed left the summary: %+v", sum)
	}
}

type failingFS struct {
	sys.FS
	fail string
}

func (f failingFS) Remove(path string) error {
	if path == f.fail {
		return errors.New("device busy")
	}
	return f.FS.Remove(path)
}

func (f failingFS) RemoveAll(path string) error {
	if path == f.fail {
		return errors.New("device busy")
	}
	return f.FS.RemoveAll(path)
}

type failingWrite struct {
	sys.FS
	fail string
}

func (f failingWrite) WriteFileAs(path string, data []byte, mode os.FileMode, uid, gid int) error {
	if path == f.fail {
		return errors.New("no space left on device")
	}
	return f.FS.WriteFileAs(path, data, mode, uid, gid)
}

// Each unit is recorded right after it is written: a write that fails on the next one leaves none a removal misses.
func TestAUnitIsRecordedAsItIsWritten(t *testing.T) {
	w := newExtWorld(t)
	service, failed := filepath.Join(w.p.Systemd, "abox-ext-test-echo.service"), filepath.Join(w.p.Systemd, "abox-ext-test-worker.service")
	osfs := w.e.B.S.FS
	w.e.B.S.FS = failingWrite{FS: osfs, fail: failed}
	if err := w.e.Apply(w.desired(extTestConfig)); err == nil {
		t.Fatal("the failed unit write was not an error")
	}
	if !there(t, service) || !slices.Contains(w.state()["ext-test"].All().Units, "abox-ext-test-echo.service") ||
		!slices.Contains(w.recorded("units", ""), "abox-ext-test-echo.service") {
		t.Fatalf("the unit written before the failure: on disk %v, recorded %+v", there(t, service), w.state()["ext-test"].All())
	}
	w.e.B.S.FS = osfs
	if err := w.e.Remove("ext-test", false); err != nil {
		t.Fatalf("remove: %v\n%s", err, w.text())
	}
	if there(t, service) {
		t.Error("the removal left the unit the failed apply wrote")
	}
}

// A purge keeps data outside the agents' home when the packages it meant to remove stay (their service may use it).
func TestAPurgeKeepsTheDataItsKeptPackagesMayUse(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", bothData)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	agentsData := filepath.Join(w.home, ".local/share/ext-test")
	for _, d := range []string{data, agentsData} {
		writeTestFile(t, filepath.Join(d, "db"), "rows", 0o600)
	}
	w.aptAlso = []string{"other-tool"} // the simulation takes another package with it: ext-test-pkg stays
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("purge: %v\n%s", err, w.text())
	}
	if w.run.Called("apt-get remove -y ext-test-pkg") || !there(t, filepath.Join(data, "db")) || there(t, agentsData) {
		t.Errorf("the package stays, its data with it, the agents' own data goes: %q\n%s", w.run.Calls(), w.text())
	}
	said := "kept the data of ext-test in /var/lib/ext-test because its packages ext-test-pkg stay installed and may still use it. " +
		"Once they are removed, delete it with sudo rm -rf /var/lib/ext-test"
	if !strings.Contains(w.err.String(), said) {
		t.Errorf("not said:\n%s", w.text())
	}
}

// A failed data purge leaves the credential its retry needs: data, then images, then credentials; what was not undone
// stays in the remnant.
func TestPurgeDeletesTheDataThenTheImagesThenTheCredentials(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(extTestConfig))
	data := filepath.Join(w.root, "var/lib/ext-test")
	writeTestFile(t, filepath.Join(data, "db"), "rows", 0o600)
	w.mustApply(ext.Desired{})
	if !w.e.B.Store.Has("ext_test_db") {
		t.Fatal("the credential kept with the data went with the removal")
	}
	delete(w.pkgs.have, "ext-test-pkg")
	const image = "ghcr.io/acme/ext-test@sha256:0123"
	w.keptEntry("ext-test", ext.Entry{Kind: ext.KindImage, Key: image})
	w.run.On("docker", "info")
	w.run.On("docker", "image", "inspect", image)

	osfs := w.e.S.FS
	w.e.S.FS = failingFS{FS: osfs, fail: data}
	if err := w.e.Remove("ext-test", true); err == nil {
		t.Fatal("the failed data purge was not an error")
	}
	if !w.e.B.Store.Has("ext_test_db") || w.run.Called("docker rmi") {
		t.Errorf("the credential went (%v) or an image was removed: %q", !w.e.B.Store.Has("ext_test_db"), w.run.Calls())
	}
	if j := w.kept()["ext-test"].Journal; !j.Has(ext.KindDataDir, "/var/lib/ext-test") || !j.Has(ext.KindImage, image) || !j.Has(ext.KindCredential, "ext_test_db") {
		t.Errorf("the remnant lost what the retry needs: %+v", j)
	}

	w.e.S.FS = osfs
	sealedAtRmi := false
	w.run.On("docker", "rmi").Responds(func(sys.Cmd) sys.Result {
		_, err := os.Stat(filepath.Join(data, "db"))
		sealedAtRmi = w.e.B.Store.Has("ext_test_db") && err != nil
		return sys.Result{}
	})
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if !w.run.Called("docker rmi "+image) || !sealedAtRmi {
		t.Errorf("the image went before the data, or after the credential: %v %q", sealedAtRmi, w.run.Calls())
	}
	if w.e.B.Store.Has("ext_test_db") {
		t.Error("the credential kept with the data stayed")
	}
	if kept := w.kept(); len(kept) != 0 {
		t.Errorf("a remnant after the purge: %+v", kept)
	}
}

func (w *extWorld) kept() ext.State {
	w.t.Helper()
	kept, err := ext.KeptOf(w.manifest())
	if err != nil {
		w.t.Fatal(err)
	}
	return kept
}

func (w *extWorld) keptEntry(id string, en ext.Entry) {
	w.t.Helper()
	if err := w.e.B.Record(func(in *box.Instance) error {
		s, kept, err := RecordsOf(in)
		if err != nil {
			return err
		}
		rec, ok := kept[id]
		if !ok {
			return fmt.Errorf("%s has no remnant", id)
		}
		rec.Journal.Assert(en, rec.Journal.Gen(), nil)
		kept[id] = rec
		return writeRecords(in, s, kept)
	}); err != nil {
		w.t.Fatal(err)
	}
}

func TestTheKeptPackagesAreThePlansAndTheApplys(t *testing.T) {
	w := newExtWorld(t)
	w.mustApply(w.desired(`{"extensions": {"ext-test": {}, "ext-dep": {}}}`))
	for _, id := range []string{"ext-test", "ext-dep"} {
		if err := w.e.update(id, func(inst *ext.Installed) {
			w.e.put(id, inst, entryWith(ext.KindPackage, "engine-pkg", ext.EntryData{Provenance: "created"}))
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.e.update("ext-dep", func(inst *ext.Installed) {
		w.e.put("ext-dep", inst, entryWith(ext.KindPackage, "dep-only-pkg", ext.EntryData{Provenance: "created"}))
	}); err != nil {
		t.Fatal(err)
	}
	w.pkgs.have["engine-pkg"], w.pkgs.have["dep-only-pkg"] = true, true
	stay := w.desired(`{"extensions": {"ext-test": {}}}`)
	changes, err := w.e.Plan(stay)
	if err != nil || len(changes) != 1 || changes[0].ID != "ext-dep" {
		t.Fatalf("plan %+v %v", changes, err)
	}
	if lines := strings.Join(changes[0].Lines, "\n"); strings.Contains(lines, "engine-pkg") || !strings.Contains(lines, "- package dep-only-pkg") {
		t.Errorf("plan lines:\n%s", lines)
	}
	w.mustApply(stay)
	if w.run.Called("apt-get remove -y engine-pkg") || !w.run.Called("apt-get remove -y dep-only-pkg") {
		t.Errorf("apply: %q", w.run.Calls())
	}
}

// abox's own Node data hook runs in its sandbox like any extension's, without ABOX_EXE.
func TestAFirstPartyNodeHookRunsSandboxedWithTheBoxsNode(t *testing.T) {
	w := newExtWorld(t)
	manifest := filepath.Join(w.catalog, "ext-test", ext.ManifestFile)
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"backup": "hooks/backup"`) {
		t.Fatalf("ext-test's hooks changed: %s", data)
	}
	writeTestFile(t, manifest, strings.Replace(string(data), `"backup": "hooks/backup"`, `"backup": "hooks/backup.ts"`, 1), 0o644)
	writeTestFile(t, filepath.Join(w.catalog, "ext-test", "hooks", "backup.ts"), "export {};\n", 0o644)
	if err := w.e.Load(); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	var ran []sys.Cmd
	w.run.On(ext.NodeBin(w.p.Tree)).Responds(func(c sys.Cmd) sys.Result {
		ran = append(ran, c)
		return sys.Result{}
	})
	w.mustApply(w.desired(extTestConfig))
	if _, err := w.e.BackupData(w.e.Cat["ext-test"], filepath.Join(w.root, "dump")); err != nil {
		t.Fatal(err)
	}

	if len(ran) != 1 || len(ran[0].Args) == 0 || ran[0].Args[0] != filepath.Join(w.catalog, "ext-test", "hooks", "backup.ts") {
		t.Fatalf("node runs: %+v", ran)
	}
	if !slices.ContainsFunc(w.run.Calls(), func(c string) bool {
		return strings.HasPrefix(c, "systemd-run ") && strings.Contains(c, "--unit=abox-hook-ext-test_backup-")
	}) {
		t.Errorf("not in a transient unit: %q", w.run.Calls())
	}
	for _, v := range []string{"ABOX_EXT_ID=ext-test", "ABOX_EXT_DIR=" + filepath.Join(w.catalog, "ext-test"), "ABOX_HOOK=backup",
		"ABOX_AGENTS_USER=abox-agent", "ABOX_AGENTS_UID=1002", "ABOX_AGENTS_HOME=" + w.home, "ABOX_ARCH=" + runtime.GOARCH} {
		if !slices.Contains(ran[0].Env, v) {
			t.Errorf("%s not in %q", v, ran[0].Env)
		}
	}
	if slices.ContainsFunc(ran[0].Env, func(v string) bool { return strings.HasPrefix(v, "ABOX_EXE=") }) {
		t.Errorf("a sandboxed hook got ABOX_EXE: %q", ran[0].Env)
	}
}

// packages.units: a unit no package ships is refused; a shipped one is enabled and started unless already active.
func TestAPackagedUnitIsShippedByThePackagesAndStarted(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", func(m map[string]any) { object(m, "packages")["units"] = []any{"ext-test-pkg.service"} })
	files := "/usr/bin/ext-test\n"
	w.run.On("dpkg-query", "-L", "ext-test-pkg").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(files)} })
	active := false
	w.onSystemctl = func(c sys.Cmd) sys.Result {
		if slices.Equal(c.Args, []string{"is-active", "--quiet", "ext-test-pkg.service"}) && !active {
			return sys.Result{ExitCode: 3}
		}
		return sys.Result{}
	}
	err := w.e.Apply(w.desired(extTestConfig))
	if err == nil || !strings.Contains(err.Error(), "packages.units: none of the packages ext-test-pkg ships ext-test-pkg.service") {
		t.Fatalf("a unit no package ships: %v", err)
	}
	files = "/usr/bin/ext-test\n/usr/lib/systemd/system/ext-test-pkg.service\n"
	w.mustApply(w.desired(extTestConfig))
	if !w.run.Called("systemctl enable --now ext-test-pkg.service") {
		t.Errorf("not enabled: %q", w.run.Calls())
	}
	active = true
	before := len(w.run.Calls())
	w.mustApply(w.desired(`{"extensions": {"ext-test": {"greeting": "ho", "ports": {"api": 18080}}}}`))
	if slices.Contains(w.run.Calls()[before:], "systemctl enable --now ext-test-pkg.service") {
		t.Errorf("an active unit enabled again: %q", w.run.Calls()[before:])
	}
}

// agents.subids: the agents get 65536 subordinate ids after every range of both files when they have none, once.
func TestTheAgentsGetTheNextFreeSubordinateIDsOnce(t *testing.T) {
	w := newExtWorld(t)
	w.edit("ext-test", func(m map[string]any) { object(m, "agents")["subids"] = true })
	template, err := os.ReadFile(filepath.Join("../../../systemd", box.FirewallUnit))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(w.p.Tree, "systemd", box.FirewallUnit), string(template), 0o644)
	subuid, subgid := w.root+"/etc/subuid", w.root+"/etc/subgid"
	writeTestFile(t, subuid, "admin:100000:65536\nother:300000:1000\n", 0o644)
	writeTestFile(t, subgid, "admin:100000:65536\nother:200000:200000\n", 0o644)
	w.run.On("usermod").Responds(func(c sys.Cmd) sys.Result { // as usermod does
		for _, f := range []string{subuid, subgid} {
			writeTestFile(t, f, w.read(f)+"abox-agent:400000:65536\n", 0o644)
		}
		return sys.Result{}
	})
	w.mustApply(w.desired(extTestConfig))
	w.mustApply(w.desired(`{"extensions": {"ext-test": {"greeting": "ho", "ports": {"api": 18080}}}}`))
	var usermod []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "usermod ") {
			usermod = append(usermod, c)
		}
	}
	if want := []string{"usermod --add-subuids 400000-465535 --add-subgids 400000-465535 abox-agent"}; !slices.Equal(usermod, want) {
		t.Errorf("usermod: %q, want %q", usermod, want)
	}
	// the firewall holds them at once: its unit names the range, and its table loads again
	calls := w.run.Calls()
	load := slices.Index(calls, "systemctl reload-or-restart "+box.FirewallUnit)
	if given := slices.Index(calls, usermod[0]); load < given {
		t.Errorf("the table did not load after the ids were given: %q", calls)
	}
	if unit := w.read(filepath.Join(w.p.Systemd, box.FirewallUnit)); !strings.Contains(unit, "400000-465535") {
		t.Errorf("the firewall's unit does not hold the ids:\n%s", unit)
	}
}

// A provider's socket hands its descriptor to its Service=, not a same-named service: a changed socket stops that
// service before restarting, and nothing names abox-ext-test-trigger-1.service.
func TestAChangedProviderSocketStopsTheServiceItHandsTo(t *testing.T) {
	w := newExtWorld(t)
	const socket, service = "abox-ext-test-trigger-1.socket", "abox-ext-test-echo.service"
	stopsFirst := func(calls []string) {
		t.Helper()
		stop, restart := slices.Index(calls, "systemctl stop "+service), -1
		for i, c := range calls {
			if c == "systemctl restart "+socket || c == "systemctl try-restart "+socket {
				restart = i
			}
		}
		if stop < 0 || restart < 0 || stop > restart {
			t.Errorf("%s not stopped before %s restarted: %q", service, socket, calls)
		}
		for _, c := range calls {
			if strings.Contains(c, "abox-ext-test-trigger-1.service") {
				t.Errorf("a call names the socket's own name as its service: %q", c)
			}
		}
	}
	d := w.desired(extTestConfig)
	stopsFirst(w.applied(d))
	if err := os.WriteFile(filepath.Join(w.p.Systemd, socket), []byte("[Socket]\nListenStream=/elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stopsFirst(w.applied(d))
	if !strings.Contains(w.read(filepath.Join(w.p.Systemd, socket)), "Service="+service+"\n") {
		t.Errorf("the socket was not put back:\n%s", w.read(filepath.Join(w.p.Systemd, socket)))
	}
}

// The doctor and preflight read a folder's pin from hostpkg's marker.
func TestTheNpmMarkerIsHostpkgs(t *testing.T) {
	if ext.NpmMarker != hostpkg.NpmMarker {
		t.Fatalf("ext.NpmMarker %q, hostpkg.NpmMarker %q", ext.NpmMarker, hostpkg.NpmMarker)
	}
}

// An extensions value that is not an object is refused.
func TestAnExtensionsValueThatIsNoObjectIsRefused(t *testing.T) {
	w := newExtWorld(t)
	if _, problems := w.e.PlanChanges(w.config(`{"extensions": ["ext-test"]}`)); !slices.Equal(problems, []string{"extensions must be an object (id: options)"}) {
		t.Errorf("a list: %q", problems)
	}
	if err := w.e.Converge(w.config(`{"extensions": ["ext-test"]}`)); err == nil || !strings.Contains(w.err.String(), "ERROR: extensions must be an object (id: options)") {
		t.Errorf("a list converged: %v\n%s", err, w.text())
	}
}
