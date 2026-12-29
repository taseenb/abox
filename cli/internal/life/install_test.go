package life

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

func TestParseInstallArgs(t *testing.T) {
	o, err := ParseInstallArgs([]string{"--check", "--admin-user", "tester", "--repos", "o/r", "--credential", "github_token=-", "--model", "a/b",
		"--small-model", "c/d", "--non-interactive", "--ext", "hindsight", "--ext", "mise",
		"--source", "/t", "--verbose", "--log", "x.log"})
	want := InstallOptions{Check: true, AdminUser: "tester", Repos: "o/r", Credentials: []GivenCredential{{"github_token", "-"}}, Model: "a/b", SmallModel: "c/d",
		NonInteractive: true, Exts: []string{"hindsight", "mise"},
		Source: "/t", SourceSet: true, Verbose: true, Log: "x.log"}
	if err != nil || !reflect.DeepEqual(o, want) {
		t.Fatalf("%v\n%+v", err, o)
	}
	if o, _ := ParseInstallArgs([]string{"--source", "/a", "--source", "/b", "--admin-user", "--check"}); o.Source != "/b" || o.AdminUser != "--check" || o.Check {
		t.Errorf("%+v", o)
	}
	if o, err := ParseInstallArgs([]string{"--check", "-h", "--bogus"}); err != nil || !o.Help {
		t.Errorf("%v %+v", err, o)
	}
	for args, want := range map[string]string{
		"--bogus":                   "unknown argument: --bogus (try --help)",
		"destination":               "unknown argument: destination (try --help)", // Never a destination
		"--secret-file":             "unknown argument: --secret-file (try --help)",
		"--admin-user tester --log": "--log needs a value (try --help)",
		"--ext":                     "--ext needs a value (try --help)",
		"--no-docker":               "unknown argument: --no-docker (try --help)",
	} {
		_, err := ParseInstallArgs(strings.Fields(args))
		if !errors.Is(err, ErrInstallUsage) || strings.TrimPrefix(err.Error(), "usage: ") != want {
			t.Errorf("%s: %v", args, err)
		}
	}
}

func TestTheModelFlagsAreProviderSlashModel(t *testing.T) {
	for flag, ok := range map[string]bool{"a/b": true, "deepseek/deepseek-flash": true, "a/b/c": true, "nope": false, "/b": false,
		"a/": false, "a /b": false, "a/ b": false, "a//b": false,
		"deepseek/deepseek-flash#max": true, "a/b/c#high": true, "a/b#": false, "#x/b": false, "a/b#x#y": false} {
		if validModelFlag(flag) != ok {
			t.Errorf("%q: %v", flag, !ok)
		}
	}
}

func TestTheTeeNeverStops(t *testing.T) {
	var log bytes.Buffer
	w := &tee{to: failingWriter{}, log: &log}
	if n, err := w.Write([]byte("line\n")); n != 5 || err != nil || log.String() != "line\n" {
		t.Errorf("%d %v %q", n, err, log.String())
	}
	var term bytes.Buffer
	w = &tee{to: &term, log: failingWriter{}}
	if n, err := w.Write([]byte("x")); n != 1 || err != nil || term.String() != "x" {
		t.Errorf("%d %v", n, err)
	}
}

func installWorld(t *testing.T) (*Install, *systest.FakeRunner, string) {
	t.Helper()
	root := t.TempDir()
	run := &systest.FakeRunner{}
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "PATH": "/usr/bin"}
	var out bytes.Buffer
	in := &Install{S: sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run, Getenv: func(k string) string { return env[k] }, Out: &out, Err: &out,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}, Test: true}
	in.out = in.S.Out
	if err := in.paths(); err != nil {
		t.Fatal(err)
	}
	return in, run, root
}

func TestTheLogNeverChangesItsDirectory(t *testing.T) {
	in, _, root := installWorld(t)
	dir := filepath.Join(root, "shared")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
		t.Fatal(err)
	}
	in.Opts.Log = filepath.Join(dir, "i.log")
	if err := in.startLogging(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dir); info.Mode() != os.ModeDir|os.ModeSticky|0o777 {
		t.Errorf("--log's directory became %v", info.Mode())
	}
	if info, err := os.Stat(in.Opts.Log); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("%v %v", info, err)
	}
	if target, _ := os.Readlink(filepath.Join(in.p.LogDir, "latest.log")); target != in.Opts.Log {
		t.Errorf("latest.log -> %s", target)
	}
}

// Every child sees the run's environment (the pinned Node first on PATH), except one started from a clean environment.
func TestEveryChildSeesTheRunsEnvironment(t *testing.T) {
	in, run, _ := installWorld(t)
	run.On("tsx")
	run.On("probe")
	in.path = "/opt/abox/node/v26.15.1/bin:/usr/bin"
	s := in.session()
	if _, err := s.Runner.Run(context.Background(), sys.Cmd{Name: "tsx", Env: []string{"X=1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Runner.Run(context.Background(), sys.Cmd{Name: "probe", CleanEnv: true, Env: []string{"Y=1"}}); err != nil {
		t.Fatal(err)
	}
	calls := run.Recorded()
	calls = calls[len(calls)-2:] // the two children (installWorld's paths looked the account up first)
	if env := calls[0].Cmd.Env; !slices.Contains(env, "PATH=/opt/abox/node/v26.15.1/bin:/usr/bin") || env[len(env)-1] != "X=1" {
		t.Errorf("tsx's environment: %q", env)
	}
	if env := calls[1].Cmd.Env; !slices.Equal(env, []string{"Y=1"}) {
		t.Errorf("a clean child got the exports: %q", env)
	}
}

func TestTheBootstrapsBuildIsRemovedWhateverTheRunDid(t *testing.T) {
	tmp := t.TempDir()
	build := func(name string, extra bool) string {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, "abox_1.2.3_linux_amd64")
		if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if extra {
			if err := os.WriteFile(filepath.Join(dir, "other"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return bin
	}
	in, _, _ := installWorld(t)
	built := build("abox-binary.help", false)
	in.S.Getenv = func(k string) string {
		switch k {
		case "ABOX_BINARY_BUILT":
			return built
		case "ABOX_BINARY_BUILT_PID":
			return strconv.Itoa(os.Getpid())
		}
		return ""
	}
	in.Opts.Help = true
	if code := in.Run(); code != 0 || fileExists(filepath.Dir(built)) {
		t.Errorf("--help: %d, the build is still there: %v", code, fileExists(filepath.Dir(built)))
	}
	own, parent := strconv.Itoa(os.Getpid()), strconv.Itoa(os.Getppid())
	for _, c := range []struct {
		bin, pid string
		kept     bool
	}{
		{build("abox-binary.more", true), own, true}, {build("elsewhere", false), own, true},
		{build("abox-binary.only", false), own, false},
		{build("abox-binary.parents", false), parent, true}, {build("abox-binary.nopid", false), "", true},
	} {
		RemoveBootstrapBuild(sys.OSFS{NoSync: true}, env(map[string]string{"ABOX_BINARY_BUILT": c.bin, "ABOX_BINARY_BUILT_PID": c.pid}))
		if fileExists(c.bin) != c.kept {
			t.Errorf("%s (pid %q): kept %v", c.bin, c.pid, !c.kept)
		}
	}
}

func TestTheInstallersPathsLookTheAccountUp(t *testing.T) {
	in, run, _ := installWorld(t)
	run.On("getent", "passwd", "abox").Prints("abox:x:998:997:abox-service-account:/srv/abox:/usr/sbin/nologin\n")
	if err := in.paths(); err != nil {
		t.Fatal(err)
	}
	if in.p.Home != "/srv/abox" || in.p.UID != "998" {
		t.Errorf("home %q uid %q, want the passwd entry's", in.p.Home, in.p.UID)
	}
}

func TestTheRunSharesTheCatalog(t *testing.T) {
	in, _, _ := installWorld(t)
	in.shareCatalog()
	key := in.getenv("ABOX_CATALOG_CACHE_KEY")
	if key != strconv.Itoa(os.Getpid()) || in.box().Cat.CacheKey != key {
		t.Errorf("key %q, the box's %q", key, in.box().Cat.CacheKey)
	}
	in, _, _ = installWorld(t)
	base := in.S.Getenv
	in.S.Getenv = func(k string) string {
		if k == "ABOX_CATALOG_CACHE_KEY" {
			return "parent"
		}
		return base(k)
	}
	in.shareCatalog()
	if in.catalogKey != "parent" || in.box().Cat.CacheKey != "parent" {
		t.Errorf("an inherited key was not kept: %q", in.catalogKey)
	}
}

// A credential operation runs with the installer's binary and exports; stdin secrets are handed over, then forgotten.
func TestTheCredentialStepsRunInProcess(t *testing.T) {
	in, _, _ := installWorld(t)
	in.Exe = "/opt/abox/bin/abox"
	in.seedModel, in.catalogKey = "deepseek/flash", "42"
	errs := map[string]error{}
	f := &fakeCreds{answer: func(op string, c apply.CredCall) error {
		fmt.Fprintf(c.S.Out, "said by %s\n", op)
		return errs[op]
	}}
	in.Creds = f
	if err := in.withCreds(f.Status); err != nil || !strings.Contains(in.S.Out.(*bytes.Buffer).String(), "said by status\n") {
		t.Fatalf("%v %q", err, in.S.Out.(*bytes.Buffer).String())
	}
	if c := f.calls[0].c; c.Exe != "/opt/abox/bin/abox" || c.SeedModel != "deepseek/flash" || c.CatalogKey != "42" || c.Ctx == nil {
		t.Errorf("the call: %+v", c)
	}
	errs["status"] = sys.ErrInterrupted
	if err := in.withCreds(f.Status); !errors.Is(err, sys.ErrInterrupted) {
		t.Errorf("the interrupt: %v", err)
	}
	errs["status"] = errors.New("anything else")
	if err := in.withCreds(f.Status); !errors.Is(err, apply.ErrSaid) {
		t.Errorf("anything else is said: %v", err)
	}
	in.Creds = nil
	if err := in.credentials(); err == nil || !strings.Contains(err.Error(), "no credential operations") {
		t.Errorf("no operations: %v", err)
	}

	// a given credential is sealed with its value on the operation's standard input, then the acquisition
	in, _, _ = installWorld(t)
	in.given = map[string]secret.Secret{"github_token": secret.FromString("ghp_x")}
	in.Opts.Credentials = []GivenCredential{{"github_token", "-"}}
	f = &fakeCreds{}
	in.Creds = f
	if err := in.credentials(); err != nil {
		t.Fatal(err)
	}
	if f.ops() != "seal github_token\nacquire --given github_token\nstatus" || f.calls[0].stdin != "ghp_x" || f.calls[1].stdin != "" {
		t.Errorf("the calls: %s", f.ops())
	}
	in.forgetGiven()
	if in.given != nil {
		t.Error("the given credentials were kept")
	}
}

// The operations in order; an interrupt from Status stops the run.
func TestTheInstallerAsksItsCredentialsInOrder(t *testing.T) {
	// no harness: no place for a model, so none is asked
	in, f, _ := appInstall(t, nil)
	in.hs = &harnessState{}
	in.Opts.NonInteractive = true
	if err := in.models(); err != nil || f.ops() != "" {
		t.Fatalf("no harness: %v, %s", err, f.ops())
	}
	in, f, _ = appInstall(t, nil)
	in.hs = &harnessState{id: "opencode"}
	in.seedModel, in.seedSmall = "a/b", "c/d"
	in.Opts.NonInteractive = true
	if err := in.models(); err != nil {
		t.Fatal(err)
	}
	if f.ops() != "models a/b c/d --non-interactive" || in.seedModel != "a/b+" || in.seedSmall != "c/d+" {
		t.Fatalf("%s; seeds %q %q", f.ops(), in.seedModel, in.seedSmall)
	}

	// Ctrl-C at the status: the run stops there, as an interrupt (exit 130)
	in, f, _ = appInstall(t, func(op string, c apply.CredCall) error {
		if op == "status" {
			return sys.ErrInterrupted
		}
		return nil
	})
	if err := in.credentials(); !errors.Is(err, sys.ErrInterrupted) || f.ops() != "acquire\nstatus" {
		t.Fatalf("%v after %s", err, f.ops())
	}
}

// Ctrl-C while a given credential is sealed stops the run there, as an interrupt; no step starts after the signal.
func TestASignalStopsTheCredentialStepsInProcess(t *testing.T) {
	in, _, _ := installWorld(t)
	stop, signal := context.WithCancel(context.Background())
	in.Stop = stop
	f := &fakeCreds{answer: func(string, apply.CredCall) error {
		signal()
		return apply.ErrSaid
	}}
	in.Creds = f
	in.given = map[string]secret.Secret{"github_token": secret.FromString("x")}
	in.Opts.Credentials = []GivenCredential{{"github_token", "/t"}}
	if err := in.credentials(); !errors.Is(err, sys.ErrInterrupted) || len(f.calls) != 1 {
		t.Fatalf("%v after %s", err, f.ops())
	}
	if err := in.withCreds(f.Status); !errors.Is(err, sys.ErrInterrupted) || len(f.calls) != 1 {
		t.Errorf("a step started after the signal: %v, %s", err, f.ops())
	}
}

// Clean-environment children of the credential steps get the run's exports of the keys a clean child keeps.
func TestTheCredentialStepsCleanChildrenSeeTheRunsPath(t *testing.T) {
	in, run, _ := installWorld(t)
	run.On("systemd-run")
	in.path = "/opt/abox/node/v26.15.1/bin:/usr/bin"
	in.seedModel = "a/b"
	f := &fakeCreds{answer: func(_ string, c apply.CredCall) error {
		_, err := c.S.Runner.Run(c.Ctx, sys.Cmd{Name: "systemd-run", CleanEnv: true, Env: []string{"Y=1"}})
		return err
	}}
	in.Creds = f
	if err := in.withCreds(f.Status); err != nil {
		t.Fatal(err)
	}
	calls := run.Recorded()
	env := calls[len(calls)-1].Cmd.Env
	if !slices.Contains(env, "PATH=/opt/abox/node/v26.15.1/bin:/usr/bin") || slices.Contains(env, "ABOX_SEED_MODEL=a/b") || env[len(env)-1] != "Y=1" {
		t.Errorf("the clean child's environment: %q", env)
	}
}

// After a signal the probe's clean-up (stopping the unit holding the decrypted credential) still runs.
func TestACredentialStepSeesTheSignalAndCleansUp(t *testing.T) {
	in, run, _ := installWorld(t)
	run.On("systemctl", "stop")
	stop, signal := context.WithCancel(context.Background())
	in.Stop = stop
	in.S.Runner = sys.StopAfter{Runner: run, Stop: stop}
	var cleaned error
	in.Creds = &fakeCreds{answer: func(_ string, c apply.CredCall) error {
		if c.Ctx.Err() != nil {
			t.Error("the step's context was done before the signal")
		}
		signal()
		if c.Ctx.Err() == nil {
			t.Error("the step's context did not end with the signal")
		}
		_, cleaned = c.S.Runner.Run(context.Background(), sys.Cmd{Name: "systemctl", Args: []string{"stop", "abox-probe-github-token-1-2"}, Quiet: true})
		return apply.ErrSaid
	}}
	if err := in.withCreds(in.Creds.Status); !errors.Is(err, sys.ErrInterrupted) {
		t.Errorf("%v", err)
	}
	if cleaned != nil {
		t.Errorf("the clean-up after the signal was refused: %v", cleaned)
	}
}

func TestAMistypedExtensionIsRefusedBeforeAnythingRuns(t *testing.T) {
	in, run, _ := installWorld(t)
	src, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	in.Src = src
	in.Opts.Exts = []string{"docker", "hindsigt"}
	before := len(run.Calls()) // the world's own account lookup
	err = in.run()
	if err == nil || err.Error() != "--ext hindsigt: no such extension. The catalog has claude-code, docker, github, hindsight, mise, opencode. Did you mean hindsight?" {
		t.Fatalf("%v", err)
	}
	if calls := run.Calls()[before:]; len(calls) != 0 {
		t.Errorf("ran %q", calls)
	}
}

// What crosses to the run's children is one list; the accounts and the catalog's key cross in the test build only.
func TestTheInstallersChildrenGetOnlyWhatCrosses(t *testing.T) {
	in, run, _ := installWorld(t)
	run.On("abox")
	in.Src, in.seedModel, in.logFile = "/src", "a/b", "/l"
	in.admin, in.adminHome, in.nonInteractive, in.path = "adm", "/home/adm", "1", "/n:/usr/bin"
	in.service = &ServiceAccount{Name: "abox", UID: "998", Group: "abox", Home: "/home/abox"}
	in.catalogKey = "42"
	if _, err := in.session().Runner.Run(context.Background(), sys.Cmd{Name: "abox", Args: []string{"doctor"}}); err != nil {
		t.Fatal(err)
	}
	calls := run.Recorded()
	got := calls[len(calls)-1].Cmd.Env
	want := []string{"ABOX_ADMIN_USER=adm", "ABOX_ADMIN_HOME=/home/adm", "ABOX_NON_INTERACTIVE=1", "PATH=/n:/usr/bin"}
	if testhooks.On {
		want = append(want, "ABOX_USER=abox", "ABOX_UID_NUM=998", "ABOX_GROUP=abox", "ABOX_HOME=/home/abox", "ABOX_CATALOG_CACHE_KEY=42")
	}
	if !slices.Equal(got, want) {
		t.Errorf("the doctor child's environment:\n got %q\nwant %q", got, want)
	}
	if in.getenv("ABOX_ADMIN_HOME") != "/home/adm" || in.getenv("ABOX_SRC") != "" {
		t.Errorf("in process, the run reads what a child would: %q %q", in.getenv("ABOX_ADMIN_HOME"), in.getenv("ABOX_SRC"))
	}
}

// The run holds one Box: what it remembers survives the next step.
func TestTheInstallAsksSystemdItsVersionOnce(t *testing.T) {
	in, run, root := installWorld(t)
	bin := filepath.Join(root, "bin")
	writeTestFile(t, filepath.Join(bin, "systemctl"), "#!/bin/sh\n", 0o755)
	base := in.S.Getenv
	in.S.Getenv = func(k string) string {
		if k == "PATH" {
			return bin
		}
		return base(k)
	}
	run.On("systemctl", "--version").Prints("systemd 257 (257.4-1)\n+PAM +AUDIT\n")
	run.On("uname", "-m").Prints("x86_64\n")
	in.box() // a Box made before the preflight (the token check) is seeded too
	in.preflight("tester", &bytes.Buffer{})
	if h, err := in.box().SandboxHost(nil); err != nil || !h.PrivatePIDs {
		t.Errorf("systemd 257 has PrivatePIDs=; the sandbox host says not (%v)", err)
	}
	if in.box() != in.box() {
		t.Error("two calls, two Boxes")
	}
	n := 0
	for _, c := range run.Calls() {
		if c == "systemctl --version" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("systemctl --version asked %d times, want once: %q", n, run.Calls())
	}
}

// The install's last doctor is asked for its JSON: the warnings it counts make the final check's line (never a count
// read from its report's last line); its report, on its standard error, is the step's details.
func TestTheInstallsLastDoctorIsReadFromItsJSON(t *testing.T) {
	in, run, _ := installWorld(t)
	var shown bytes.Buffer
	in.S.Out, in.S.Err = &shown, &shown
	run.OnCmd(func(c sys.Cmd) bool {
		return filepath.Base(c.Name) == "abox" && slices.Equal(c.Args, []string{"doctor", "--after-install", "--json"})
	}).Prints(`{"ok": 40, "warn": 2, "plan": 0, "fail": 0, "checks": [{"status": "warn", "name": "x", "detail": "y"}]}`).
		Complains("  [warn] x — y\n\ndoctor: 40 ok, 0 planned, 9 warning(s), 0 failure(s)\n")
	if err := in.finalVerification(); err != nil {
		t.Fatal(err)
	}
	if words, warn := in.finalSaid(); words != "Final check: the doctor found 2 warnings. See them with sudo abox doctor" || !warn {
		t.Errorf("%q %v", words, warn)
	}
	in.doctorWarn = 1
	if words, _ := in.finalSaid(); words != "Final check: the doctor found 1 warning. See it with sudo abox doctor" {
		t.Errorf("one warning: %q", words)
	}
	if !strings.Contains(shown.String(), "  [warn] x — y\n") || strings.Contains(shown.String(), `"checks"`) {
		t.Errorf("the report, not the JSON, is the step's: %q", shown.String())
	}
	for _, report := range []string{"", "doctor: 1 ok, 0 planned, 3 warning(s), 0 failure(s)\n", `{"warn": "3"}`} {
		if n := doctorWarnings([]byte(report)); n != 0 {
			t.Errorf("%q counts %d warnings", report, n)
		}
	}
}

// The install's last doctor is bounded, and a doctor stopped by the bound names the command to run again.
func TestTheInstallsLastDoctorIsBounded(t *testing.T) {
	in, run, _ := installWorld(t)
	isDoctor := func(c sys.Cmd) bool {
		return filepath.Base(c.Name) == "abox" && slices.Equal(c.Args, []string{"doctor", "--after-install", "--json"})
	}
	run.OnCmd(isDoctor).Fails(fmt.Errorf("stopped: %w", context.DeadlineExceeded))
	err := in.finalVerification()
	if err == nil || err.Error() != "the doctor did not finish within 30 minutes after the install and was stopped. Run sudo abox doctor" {
		t.Errorf("%v", err)
	}
	for _, c := range run.Recorded() {
		if isDoctor(c.Cmd) && c.Cmd.Timeout != sys.TimeoutDoctor {
			t.Errorf("the doctor's bound: %v", c.Cmd.Timeout)
		}
	}
}
