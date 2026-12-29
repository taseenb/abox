package life

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type servicesWorld struct {
	t          *testing.T
	run        *systest.FakeRunner
	p          box.Paths
	root       string
	env        map[string]string
	v          *Services
	out, err   bytes.Buffer
	slept      []time.Duration
	states     map[string][]string // unit -> what is-active answers, one per call (the last repeats)
	failing    map[string]bool     // "systemctl VERB UNIT" that fail
	health     bool
	socketDown bool              // abox-web.socket inactive
	groups     map[string]bool   // the group database (getent group, groupadd)
	members    map[string]string // a group's members, as getent lists them
}

// sealsInTheClear answers systemd-creds encrypt: the gateway's secret is sealed on every agentd step.
func sealsInTheClear(r *systest.FakeRunner) {
	r.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
}

func newServicesWorld(t *testing.T) *servicesWorld {
	t.Helper()
	root := t.TempDir()
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	w := &servicesWorld{t: t, run: &systest.FakeRunner{}, root: root, env: map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"},
		states: map[string][]string{}, failing: map[string]bool{}, health: true, groups: map[string]bool{}}
	p, err := box.PathsFromEnv(func(k string) string { return w.env[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.UID = "1001"
	w.p = p
	src := filepath.Join(root, "src")
	for _, name := range []string{"agentd-wrapper", "web-wrapper", "workspace-helper"} {
		writeTestFile(t, filepath.Join(src, "bin", name), name, 0o755)
	}
	if out, err := exec.Command("cp", "-R", filepath.Join(repo, "systemd"), filepath.Join(src, "systemd")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	w.env["ABOX_SRC"] = src
	// the person's account's home: the gateway's secret is written there (EnsureDev made it before the services)
	for _, d := range []string{p.Bin, p.Etc, p.Systemd, filepath.Join(root, "home", "abox-dev")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sealsInTheClear(w.run)
	w.run.On("systemctl", "is-active").Responds(func(c sys.Cmd) sys.Result {
		unit := c.Args[len(c.Args)-1]
		answers := w.states[unit]
		state := "active"
		if len(answers) > 0 {
			state = answers[0]
			if len(answers) > 1 {
				w.states[unit] = answers[1:]
			}
		}
		code := 0
		if state != "active" {
			code = 3
		}
		return sys.Result{Stdout: []byte(state + "\n"), ExitCode: code}
	})
	// the socket that holds the web port, as systemd reports it: active on the box's port unless a test says otherwise
	w.run.On("systemctl", "show", "-p", "ActiveState", "-p", "Listen", box.WebSocketUnit).Responds(func(sys.Cmd) sys.Result {
		if w.socketDown {
			return sys.Result{Stdout: []byte("ActiveState=inactive\n")}
		}
		return sys.Result{Stdout: []byte("ActiveState=active\nListen=127.0.0.1:49381 (Stream)\n")}
	})
	w.run.On("systemctl").Responds(func(c sys.Cmd) sys.Result {
		if w.failing["systemctl "+strings.Join(c.Args, " ")] {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{}
	})
	w.run.On("loginctl")
	w.run.On(sys.StubHTTPProgram, "GET").Responds(func(sys.Cmd) sys.Result {
		if !w.health {
			return sys.Result{ExitCode: 7}
		}
		return sys.Result{Stdout: []byte("200\n")}
	})
	w.run.On("getent", "group").Responds(func(c sys.Cmd) sys.Result {
		if len(c.Args) > 1 && w.groups[c.Args[1]] {
			return sys.Result{Stdout: []byte(c.Args[1] + ":x:990:" + w.members[c.Args[1]] + "\n")}
		}
		return sys.Result{ExitCode: 2}
	})
	w.run.On("getent").Exits(2)
	w.run.On("groupadd").Responds(func(c sys.Cmd) sys.Result {
		w.groups[c.Args[len(c.Args)-1]] = true
		return sys.Result{}
	})
	w.run.On("systemd-tmpfiles")
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(k string) string { return w.env[k] }, Out: &w.out, Err: &w.err,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }, HTTP: sys.StubViaRunner{}}
	inst := initInstance(t, s, p, "tester", root+"/home/tester")
	w.v = &Services{Ctx: context.Background(), S: s, P: p, Box: apply.New(context.Background(), s, p, false), Inst: inst, Src: src,
		Sleep: func(d time.Duration) { w.slept = append(w.slept, d) }}
	return w
}

func (w *servicesWorld) text() string {
	return strings.ReplaceAll(w.out.String()+"--\n"+w.err.String(), w.root, "<ROOT>")
}

func (w *servicesWorld) systemctlCalls() []string {
	var out []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "systemctl ") {
			out = append(out, c)
		}
	}
	return out
}

func TestAgentdIsStep30(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	// the registry's order (each contract.json's group)
	want := "\n== agent wrappers and units\n   created the group abox-agent-harness-1\n" +
		"   created the group abox-repo-host-1\n   created the group abox-run-state-1\n   created the group abox-trigger-1\n" +
		"   created the group abox-harness-claude-code\n   created the group abox-harness-opencode\n" +
		"   made the git gateway's secret: sealed for abox-gateway.service and in <ROOT>/home/abox-dev/.git-credentials\n" +
		"\n== control directory and standby file\n" +
		"   created <ROOT>/etc/abox/STANDBY (the box is on standby until sudo abox standby off)\n" +
		"\n== linger so user services survive logout\n   linger enabled for abox\n   linger enabled for abox-agent\n" +
		"\n== enable the daemon\nactive\n   done in 0s\n--\n"
	if w.text() != want {
		t.Errorf("output:\n%s\nwant:\n%s", w.text(), want)
	}
	// no second reload; the OpenCode server is the harness extension's unit
	tail := []string{"systemctl daemon-reload", "systemctl enable --now abox-restart-owed.path",
		"systemctl is-active --quiet abox-gateway.socket", "systemctl daemon-reload", "systemctl enable abox-gateway.service", "systemctl restart abox-gateway.service", "systemctl daemon-reload",
		"systemctl enable --now abox-dev-scratch.timer", "systemctl enable abox-agentd.service",
		"systemctl restart abox-agentd.service", "systemctl is-active abox-agentd.service"}
	if got := w.systemctlCalls(); len(got) < len(tail) || !slices.Equal(got[len(got)-len(tail):], tail) {
		t.Errorf("systemctl: %q", got)
	}
	if info, err := os.Stat(filepath.Join(w.p.Etc, "STANDBY")); err != nil || info.Size() != 0 || info.Mode().Perm() != 0o644 {
		t.Errorf("STANDBY %v %v", info, err)
	}
	for _, name := range []string{"dev-up", "dev-down"} {
		if _, err := os.Lstat(filepath.Join(w.p.LocalBin, name)); err == nil {
			t.Errorf("%s is linked", name)
		}
	}

	w.out.Reset()
	if err := os.Chmod(filepath.Join(w.p.Etc, "STANDBY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.v.Agentd(); err != nil || !strings.Contains(w.text(), "   standby file present: <ROOT>/etc/abox/STANDBY\n") {
		t.Errorf("%v %s", err, w.text())
	}
	if info, _ := os.Stat(filepath.Join(w.p.Etc, "STANDBY")); info.Mode().Perm() != 0o644 {
		t.Errorf("%v", info.Mode())
	}
}

// Under the install's progress each part of the services' steps is a wait: its words on the spinner while it runs, no
// line, a failed one too (the install's step says it); the output keeps its banners.
func TestTheServicesPartsAreWaitsUnderTheInstallsProgress(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	p := &progressLog{starts: true}
	w.v.Progress = p
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	want := "start Agent wrappers and units|true |start The standby file|true |start Linger for the accounts' services|true |" +
		"start Starting agentd|true "
	if got := strings.Join(p.lines, "|"); got != want {
		t.Errorf("parts\n%q\nwant\n%q", got, want)
	}
	if !strings.Contains(w.text(), "\n== enable the daemon\n") {
		t.Errorf("the banners left the output: %s", w.text())
	}
	p.lines = nil
	if err := w.v.Web(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if got := strings.Join(p.lines, "|"); got != "start Starting the web UI|true " {
		t.Errorf("the web UI's part: %q", got)
	}
	p.lines = nil
	w.failing["systemctl restart abox-agentd.service"] = true
	if err := w.v.Agentd(); err == nil {
		t.Fatalf("the daemon's failure passed: %s", w.text())
	}
	if got := p.lines[len(p.lines)-1]; got != "false " {
		t.Errorf("a failed part leaves a line: %q", p.lines)
	}
}

func TestAgentdOutsideATest(t *testing.T) {
	w := newServicesWorld(t)
	if err := w.v.Agentd(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(w.run.Calls(), "systemctl start user@1001.service") || len(w.slept) != 20 ||
		!strings.Contains(w.text(), "abox: warning: the user manager bus for abox is not ready. Its user units may start only after abox logs in again\n") {
		t.Errorf("%d sleeps\n%s", len(w.slept), w.text())
	}

	w = newServicesWorld(t)
	w.v.Test = true
	w.states["abox-agentd.service"] = []string{"activating", "activating", "active"}
	if err := w.v.Agentd(); err != nil || !strings.Contains(w.text(), "\n== enable the daemon\nactive\n") {
		t.Errorf("%v\n%s", err, w.text())
	}
	if len(w.slept) != 2 {
		t.Errorf("slept %v", w.slept)
	}
	w = newServicesWorld(t)
	w.v.Test = true
	w.states["abox-agentd.service"] = []string{"failed"}
	if err := w.v.Agentd(); err == nil || err.Error() != "abox-agentd.service is failed" || !strings.Contains(w.text(), "daemon\nfailed\n") {
		t.Errorf("%v\n%s", err, w.text())
	}
	w = newServicesWorld(t)
	w.v.Test = true
	w.states["abox-agentd.service"] = []string{"activating"}
	if err := w.v.Agentd(); err == nil || err.Error() != "abox-agentd.service is activating" || len(w.slept) != 30 {
		t.Errorf("%v %d", err, len(w.slept))
	}
	for _, call := range []string{"systemctl daemon-reload", "systemctl restart abox-agentd.service"} {
		w = newServicesWorld(t)
		w.v.Test = true
		w.failing[call] = true
		if err := w.v.Agentd(); err == nil || !strings.HasPrefix(err.Error(), call+": exit 1") {
			t.Errorf("%s: %v", call, err)
		}
	}
}

func TestWebIsStep35(t *testing.T) {
	w := newServicesWorld(t)
	if err := w.v.Web(); err != nil {
		t.Fatal(err)
	}
	if w.text() != "\n== web UI\n   the web UI is listening on 127.0.0.1:49381. Get a login link with sudo abox web\n   done in 0s\n--\n" {
		t.Errorf("%q", w.text())
	}
	data, _ := os.ReadFile(w.p.Instance)
	if in, err := box.ReadInstance(data); err != nil || !in.WebEnabled() || !strings.Contains(string(data), `"enabled": true`) {
		t.Errorf("the choice was not recorded: %s", data)
	}
	if !fileExists(filepath.Join(w.p.Systemd, box.WebSocketUnit)) || !slices.Contains(w.run.Calls(), "systemctl restart abox-web.service") {
		t.Errorf("no web socket: %q", w.run.Calls())
	}
	if !slices.Contains(w.run.Calls(), "systemctl enable --now "+box.AdminSocketUnit) || !fileExists(filepath.Join(w.p.Systemd, box.AdminServiceUnit)) {
		t.Errorf("no admin helper: %q", w.run.Calls())
	}

	w = newServicesWorld(t)
	w.socketDown = true
	if err := w.v.Web(); err != nil ||
		!strings.Contains(w.text(), "abox: warning: 127.0.0.1:49381 answers, but not through abox-web.socket (abox-web.socket is inactive). Another process may hold the port. Run sudo abox doctor after the install\n") {
		t.Errorf("%v %s", err, w.text())
	}

	w = newServicesWorld(t)
	w.health = false
	if err := w.v.Web(); err != nil || len(w.slept) != 40 ||
		!strings.Contains(w.text(), "abox: warning: abox-web.service is not answering on 127.0.0.1:49381 yet. Run sudo abox doctor after the install\n") {
		t.Errorf("%v %d %s", err, len(w.slept), w.text())
	}
	w = newServicesWorld(t)
	w.failing["systemctl restart abox-web.service"] = true
	if err := w.v.Web(); err != nil ||
		!strings.Contains(w.text(), "abox: warning: abox-web.service could not be started. Read sudo journalctl -u abox-web.service, then run sudo abox doctor --fix\n") {
		t.Errorf("%v %s", err, w.text())
	}
	w = newServicesWorld(t)
	recordIn(t, w.v.Inst, func(in *box.Instance) { in.SetWebEnabled(false) })
	if err := w.v.Web(); err != nil || !slices.Contains(w.run.Calls(), "systemctl disable --now abox-web.socket abox-web.service") ||
		!strings.Contains(w.text(), "   the web UI is installed but turned off. Turn it on with sudo abox web enable\n") ||
		slices.Contains(w.run.Calls(), "systemctl restart abox-web.service") ||
		!slices.Contains(w.run.Calls(), "systemctl enable --now "+box.AdminSocketUnit) {
		t.Errorf("%v %s %q", err, w.text(), w.run.Calls())
	}
	w = newServicesWorld(t)
	writeTestFile(t, w.p.Instance, "{", 0o644)
	if !w.v.webEnabled() {
		t.Errorf("an unreadable manifest turned the web UI off")
	}
}

// loginctl's own words reach the admin when it fails; a signal stops the waits at once.
func TestServicesSayLoginctlsWordsAndStopOnASignal(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	w.run = &systest.FakeRunner{}
	sealsInTheClear(w.run)
	w.run.On("loginctl").Complains("Could not enable linger: Access denied\n").Exits(1)
	w.run.On("systemctl")
	w.run.On("getent").Exits(2)
	w.run.On("groupadd")
	w.run.On("systemd-tmpfiles")
	w.v.S.Runner = w.run
	w.v.Box = apply.New(context.Background(), w.v.S, w.p, false)
	if err := w.v.Agentd(); err == nil || !strings.Contains(w.err.String(), "Could not enable linger: Access denied\n") {
		t.Errorf("%v %q", err, w.err.String())
	}

	stop, cancel := context.WithCancel(context.Background())
	cancel()
	w = newServicesWorld(t)
	w.v.Stop = stop
	w.health = false
	if err := w.v.Web(); err != sys.ErrInterrupted || len(w.slept) != 0 || strings.Contains(w.text(), "abox: warning:") {
		t.Errorf("web: %v %d %s", err, len(w.slept), w.text())
	}
	w = newServicesWorld(t)
	w.v.Stop = stop
	w.run = &systest.FakeRunner{}
	w.run.On("systemctl", "enable", "abox-web.service").Fails(sys.ErrInterrupted)
	w.run.On("systemctl")
	w.run.On("getent").Exits(2)
	w.v.S.Runner = w.run
	w.v.Box = apply.New(context.Background(), w.v.S, w.p, false)
	if err := w.v.Web(); err != sys.ErrInterrupted || strings.Contains(w.text(), "abox: warning:") {
		t.Errorf("web refused: %v %s", err, w.text())
	}
	w = newServicesWorld(t)
	w.v.Stop = stop
	if err := w.v.Agentd(); err != sys.ErrInterrupted || len(w.slept) != 0 || strings.Contains(w.text(), "abox: warning:") {
		t.Errorf("agentd: %v %d %s", err, len(w.slept), w.text())
	}
}

// An existing provider group is used, and a member besides abox's accounts is said.
func TestAProviderGroupWithAnotherMemberIsSaid(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	w.groups["abox-trigger-1"], w.members = true, map[string]string{"abox-trigger-1": "abox,bob"}
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if calls := strings.Join(w.run.Calls(), "\n"); strings.Contains(calls, "groupadd --system abox-trigger-1") {
		t.Errorf("the group made again:\n%s", calls)
	}
	want := "abox: warning: the group abox-trigger-1 holds bob, not an account of abox's. Each member can read the providers' sockets. " +
		"Run sudo gpasswd -d bob abox-trigger-1 to remove it\n"
	if !strings.Contains(w.err.String(), want) || strings.Contains(w.err.String(), "abox-repo-host-1") {
		t.Errorf("stderr:\n%s\nwant %s", w.err.String(), want)
	}
}

// The install makes each provider group once, applies the tmpfiles.d file and records it for the uninstall; a second
// run makes nothing again.
func TestAgentdMakesTheProvidersGroupsAndTheirFolder(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	calls := strings.Join(w.run.Calls(), "\n")
	for _, g := range []string{"abox-trigger-1", "abox-repo-host-1", "abox-agent-harness-1"} {
		if !strings.Contains(calls, "groupadd --system "+g) || !w.groups[g] {
			t.Errorf("no group %s:\n%s", g, calls)
		}
	}
	// memory@1 is a URL: no group
	if strings.Contains(calls, "abox-memory-1") {
		t.Errorf("the group abox-memory-1 is made:\n%s", calls)
	}
	// each release harness's own group and runtime folder, installed or not
	for _, g := range []string{"abox-harness-claude-code", "abox-harness-opencode"} {
		if !strings.Contains(calls, "groupadd --system "+g) || !w.groups[g] {
			t.Errorf("no group %s:\n%s", g, calls)
		}
	}
	runConf := filepath.Join(w.root, "usr", "lib", "tmpfiles.d", "abox-harnesses.conf")
	if got, err := os.ReadFile(runConf); err != nil || !strings.Contains(string(got), "\nd /run/claude-code 0700 - - -\n") ||
		!strings.Contains(string(got), "\nd /run/opencode 0700 - - -\n") {
		t.Errorf("the harnesses' tmpfiles.d file (%v):\n%s", err, got)
	}
	if h, install := strings.Index(calls, "systemd-tmpfiles --create abox-harnesses.conf"), strings.Index(calls, "systemctl restart abox-agentd.service"); h < 0 || install < h {
		t.Errorf("the harnesses' folders are not made before the units start:\n%s", calls)
	}
	tmpfiles, install := strings.Index(calls, "systemd-tmpfiles --create abox.conf"), strings.Index(calls, "systemctl restart abox-agentd.service")
	if tmpfiles < 0 || install < tmpfiles {
		t.Errorf("the folder is not made before the units start:\n%s", calls)
	}
	conf := filepath.Join(w.root, "usr", "lib", "tmpfiles.d", "abox.conf")
	repo, _ := filepath.Abs("../../..")
	want, _ := os.ReadFile(filepath.Join(repo, "systemd", "abox.tmpfiles"))
	if got, err := os.ReadFile(conf); err != nil || string(got) != string(want) ||
		!strings.Contains(string(got), "d /run/abox-svc 0755 root root -\n") ||
		!strings.Contains(string(got), "d /run/abox-svc/repo-host-1 0750 root abox-repo-host-1 -\n") ||
		!strings.Contains(string(got), "d /run/abox-svc/agent-harness-1 0750 root abox-agent-harness-1 -\n") ||
		!strings.Contains(string(got), "d /run/abox-svc/run-state-1 0750 root abox-run-state-1 -\n") {
		t.Errorf("the tmpfiles.d file (%v):\n%s", err, got)
	}
	manifest, _ := os.ReadFile(w.p.Instance)
	if !strings.Contains(string(manifest), `"path": "`+conf+`"`) || !strings.Contains(string(manifest), `"path": "`+runConf+`"`) || !strings.Contains(string(manifest), `"path": "`+w.root+`/run/abox-svc"`) {
		t.Errorf("not recorded:\n%s", manifest)
	}
	mark := len(w.run.Calls())
	if err := w.v.Agentd(); err != nil {
		t.Fatal(err)
	}
	if again := strings.Join(w.run.Calls()[mark:], "\n"); strings.Contains(again, "groupadd") {
		t.Errorf("a second run made a group again:\n%s", again)
	}
}

// A command given writers gets no default bound from the runner: these steps name theirs.
func TestTheTmpfilesStepIsBounded(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	seen := false
	for _, c := range w.run.Recorded() {
		if c.Cmd.Name == "systemd-tmpfiles" {
			seen = true
			if c.Cmd.Timeout != sys.TimeoutSystemctl {
				t.Errorf("%s: bound %v, want %v", c.Cmd.Describe(), c.Cmd.Timeout, sys.TimeoutSystemctl)
			}
		}
		if (c.Cmd.Stdout != nil || c.Cmd.Stderr != nil) && c.Cmd.Timeout == 0 {
			t.Errorf("%s: streamed with no bound", c.Cmd.Describe())
		}
	}
	if !seen {
		t.Fatalf("no systemd-tmpfiles run:\n%s", strings.Join(w.run.Calls(), "\n"))
	}
}

// The install's steps share one Box: no core unit is enabled twice.
func TestTheInstallEnablesNoCoreUnitTwice(t *testing.T) {
	w := newServicesWorld(t)
	w.v.Test = true
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	b := w.v.Box
	if err := b.InstallServiceUnits(); err != nil {
		t.Fatal(err)
	}
	b.Ensure("abox-opencode.service")
	b.Ensure("abox-agentd.service")
	n := map[string]int{}
	for _, c := range w.run.Calls() {
		if rest, ok := strings.CutPrefix(c, "systemctl enable "); ok {
			f := strings.Fields(rest)
			n[f[len(f)-1]]++
		}
	}
	for unit, k := range n {
		if k > 1 {
			t.Errorf("%s enabled %d times, want once", unit, k)
		}
	}
	if n["abox-agentd.service"] != 1 || n[box.WorkspaceSocketUnit] != 1 {
		t.Errorf("enables %v: the core units must be enabled", n)
	}
}

// The agents' user manager's drop-in is written before linger starts the manager; a manager that runs
// already restarts under a drop-in that changed. Systemd says whether it must (apply.AskUserManager): a
// manager that started before its drop-in restarts also when the drop-in is unchanged (a restart that failed is tried
// again at the next upgrade), and one that started after it, or does not run, does not. A changed drop-in restarts a running manager whatever its start time says (the write is the proof);
// an answer that cannot say restarts nothing and warns.
// A wall that cannot be written stops the agents' linger, which would start their
// user manager without it.
func TestNoLingerWithoutTheUserManagersWall(t *testing.T) {
	w := newServicesWorld(t)
	w.env[box.AgentUIDEnv] = "1002"
	if err := os.MkdirAll(box.AgentAccountOf(w.p, w.v.S.Getenv, nil).Home, 0o755); err != nil {
		t.Fatal(err)
	}
	// a file where the drop-in's folder goes: the drop-in cannot be written
	dir := filepath.Dir(apply.UserWallDropIn(w.p, "1002"))
	writeTestFile(t, dir, "not a folder", 0o644)
	if err := w.v.Agentd(); err == nil || !strings.Contains(err.Error(), "user@1002.service.d") {
		t.Errorf("a wall that cannot be written: %v, want an error naming user@1002.service.d\n%s", err, w.text())
	}
	if slices.Contains(w.run.Calls(), "loginctl enable-linger abox-agent") {
		t.Errorf("the agents' linger was enabled without the wall: %q", w.run.Calls())
	}
}

func TestTheUserManagersWallComesBeforeLinger(t *testing.T) {
	w := newServicesWorld(t)
	w.env[box.AgentUIDEnv] = "1002"
	home := box.AgentAccountOf(w.p, w.v.S.Getenv, nil).Home
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	dropIn := apply.UserWallDropIn(w.p, "1002")
	const before, after = "Mon 2000-01-03 00:00:00 UTC", "Fri 2100-01-01 00:00:00 UTC"
	since, code := before, 0
	ask := "systemctl show --timestamp=utc -p ActiveState -p ActiveEnterTimestamp -p DropInPaths -p NeedDaemonReload user@1002.service"
	w.run.OnFirst(func(c sys.Cmd) bool { return c.Name == "systemctl" && "systemctl "+strings.Join(c.Args, " ") == ask }).
		Responds(func(sys.Cmd) sys.Result {
			state := "active"
			if answers := w.states["user@1002.service"]; len(answers) > 0 {
				state = answers[0]
			}
			return sys.Result{Stdout: []byte("ActiveState=" + state + "\nActiveEnterTimestamp=" + since + "\nDropInPaths=" + dropIn + "\nNeedDaemonReload=no\n"),
				ExitCode: code}
		})
	if err := w.v.Agentd(); err != nil {
		t.Fatalf("%v\n%s", err, w.text())
	}
	if data, err := os.ReadFile(dropIn); err != nil || !strings.Contains(string(data), "\n[Service]\nTemporaryFileSystem=") {
		t.Fatalf("the drop-in: %q %v", data, err)
	}
	calls := w.run.Calls()
	at := func(call string) int {
		t.Helper()
		i := slices.Index(calls, call)
		if i < 0 {
			t.Fatalf("no %q in %q", call, calls)
		}
		return i
	}
	// after the person's linger: a reload, systemd's answer, the restart, then the agents' linger
	want := []string{"systemctl daemon-reload", ask, "systemctl restart user@1002.service", "loginctl enable-linger abox-agent"}
	if i := at("systemctl start user@1001.service") + 1; i+len(want) > len(calls) || !slices.Equal(calls[i:i+len(want)], want) {
		t.Errorf("order: %q", calls)
	}
	if !strings.Contains(w.text(), "restarted user@1002.service (its drop-in changed), so it sees no harness's own files") {
		t.Errorf("the restart is not said: %s", w.text())
	}

	// unchanged, the manager started after it: nothing; started before it (a restart that failed): a reload and the
	// restart, which fails here and warns, and the next run tries again; a changed drop-in with no manager running: no
	// restart either (linger starts it). A changed drop-in and a running manager that started after it (the
	// same second, a clock stepped back) or whose start time does not parse: restarted; an answer that cannot
	// say, the drop-in unchanged or changed: no restart, a warning
	for _, c := range []struct {
		name, since, state, why string
		code                    int
		edit, fail, again       bool
		unknown                 bool
	}{
		{"after", after, "active", "", 0, false, false, false, false},
		{"before, failing", before, "active", "(it started before its drop-in was written)", 0, false, true, true, false},
		{"before, again", before, "active", "(it started before its drop-in was written)", 0, false, false, true, false},
		{"not running", before, "inactive", "", 0, true, false, false, false},
		{"changed, after", after, "active", "(its drop-in changed)", 0, true, false, true, false},
		{"changed, no time", "n/a", "active", "(its drop-in changed)", 0, true, false, true, false},
		{"no time", "n/a", "active", "", 0, false, false, false, true},
		{"not asked", before, "active", "", 1, false, false, false, true},
		{"changed, not asked", before, "active", "", 1, true, false, false, true},
	} {
		n := len(w.run.Calls())
		since, code, w.states["user@1002.service"] = c.since, c.code, []string{c.state}
		w.failing["systemctl restart user@1002.service"] = c.fail
		if c.edit {
			if err := os.WriteFile(dropIn, []byte("[Service]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		w.out.Reset()
		w.err.Reset()
		w.v.Box = apply.New(context.Background(), w.v.S, w.p, false) // each upgrade its own process
		if err := w.v.Agentd(); err != nil {
			t.Fatalf("%s: %v\n%s", c.name, err, w.text())
		}
		later := w.run.Calls()[n:]
		restart := slices.Index(later, "systemctl restart user@1002.service")
		if restarted := restart >= 0; restarted != c.again {
			t.Errorf("%s: restarted %v, want %v: %q", c.name, restarted, c.again, later)
		}
		if reload := slices.Index(later, "systemctl daemon-reload"); c.again && (reload < 0 || reload > restart) {
			t.Errorf("%s: no reload before the restart: %q", c.name, later)
		}
		if warned := strings.Contains(w.text(), "or the next upgrade restarts the manager"); warned != c.fail {
			t.Errorf("%s: the failed restart's warning %v, want %v:\n%s", c.name, warned, c.fail, w.text())
		}
		if c.why != "" && !c.fail && !strings.Contains(w.text(), "restarted user@1002.service "+c.why+", so it sees no harness's own files") {
			t.Errorf("%s: the restart is not said %s:\n%s", c.name, c.why, w.text())
		}
		if warned := strings.Contains(w.text(), "could not tell whether user@1002.service runs with its drop-in's wall"); warned != c.unknown {
			t.Errorf("%s: the unknown answer's warning %v, want %v:\n%s", c.name, warned, c.unknown, w.text())
		}
	}
	code = 0

	// a process that has not reloaded systemd yet, the drop-in unchanged and the manager lagging: it reloads, then
	// restarts (in Agentd an earlier step's reload already holds)
	since, w.states["user@1002.service"] = before, []string{"active"}
	w.failing["systemctl restart user@1002.service"] = false
	w.v.Box = apply.New(context.Background(), w.v.S, w.p, false)
	n := len(w.run.Calls())
	if err := w.v.wallUserManager(w.v.Box.Agents()); err != nil {
		t.Fatal(err)
	}
	later := slices.DeleteFunc(w.run.Calls()[n:], func(c string) bool { return strings.HasPrefix(c, "getent ") })
	if want := []string{ask, "systemctl daemon-reload", "systemctl restart user@1002.service"}; !slices.Equal(later, want) {
		t.Errorf("an unchanged drop-in, a lagging manager: %q, want %q", later, want)
	}
}
