package diag

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The oracle is cli/testdata/golden/diag/run.

type runWorld struct {
	t        *testing.T
	root     string
	env      map[string]string
	p        box.Paths
	run      *systest.FakeRunner
	out, err bytes.Buffer
}

const runConfig = `{"schema_version": 4, "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`

func newRunWorld(t *testing.T) *runWorld {
	t.Helper()
	root := t.TempDir()
	w := &runWorld{t: t, root: root, run: &systest.FakeRunner{}}
	w.env = map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_USER": "abox", "ABOX_GROUP": "abox"}
	p, err := box.PathsFromEnv(func(k string) string { return w.env[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	w.write(p.ConfigDeployed, runConfig, 0o644)
	w.write(filepath.Join(p.Tree, "bin", "agentd-wrapper"), "#!/bin/sh\n", 0o755)
	for _, name := range []string{"github_token", "provider_deepseek"} {
		w.write(filepath.Join(p.Credstore, box.CredentialFile(name)), "sealed-by-the-test-stub\n", 0o600)
	}
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		args := c.Args
		for i, a := range args {
			if strings.HasSuffix(a, "/bin/agentd-wrapper") {
				args = args[i+1:]
				break
			}
		}
		return sys.Result{Stdout: []byte("agentd-wrapper: " + strings.Join(args, " ") + "\n")}
	})
	return w
}

func (w *runWorld) write(path, body string, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *runWorld) cycle(opt CycleOptions) (int, error) {
	s := sys.Session{
		In:     strings.NewReader(""),
		Out:    &w.out,
		Err:    &w.err,
		Getenv: func(k string) string { return w.env[k] },
		FS:     sys.OSFS{NoSync: true},
		Runner: w.run,
	}
	return Cycle(context.Background(), s, w.p, false, opt)
}

func runGolden(t *testing.T, name string) (stdout string, calls []string) {
	t.Helper()
	stdout = clitest.Replayed(t, "diag", "run/"+name, "stdout")
	calls = strings.Split(strings.TrimSuffix(clitest.Replayed(t, "diag", "run/"+name, "calls"), "\n"), "\n")
	return stdout, calls
}

func (w *runWorld) calls() []string {
	var lines []string
	for _, c := range w.run.Calls() {
		lines = append(lines, strings.ReplaceAll(c, w.root, "<ROOT>"))
	}
	return lines
}

func TestCycleIsTheRecordedUnit(t *testing.T) {
	for _, tc := range []struct {
		name string
		opt  CycleOptions
	}{
		{"dry-run", CycleOptions{DryRun: true}},
		{"once", CycleOptions{}},
		{"dry-run-ignore-pause", CycleOptions{DryRun: true, IgnorePause: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRunWorld(t)
			code, err := w.cycle(tc.opt)
			if err != nil || code != 0 {
				t.Fatalf("cycle: %d %v", code, err)
			}
			stdout, calls := runGolden(t, tc.name)
			if got := w.calls(); strings.Join(got, "\n") != strings.Join(calls, "\n") {
				t.Errorf("calls:\n got %q\nwant %q", got, calls)
			}
			if w.out.String() != stdout || w.err.Len() != 0 {
				t.Errorf("stdout %q (want %q), stderr %q", w.out.String(), stdout, w.err.String())
			}
		})
	}
}

func TestCycleArgsTheDaemonsOptions(t *testing.T) {
	p, _ := box.PathsFromEnv(func(string) string { return "" }, nil)
	file := func(name string) string { return "/c/" + name }
	tail := func(opt CycleOptions) string {
		args := CycleArgs(p, file, nil, opt)
		for i, a := range args {
			if a == p.Tree+"/bin/agentd-wrapper" {
				return strings.Join(args[i+1:], " ")
			}
		}
		t.Fatalf("no wrapper in %q", args)
		return ""
	}
	for opt, want := range map[CycleOptions]string{
		{}:                               "--once",
		{DryRun: true}:                   "--dry-run",
		{IgnorePause: true}:              "--ignore-pause --once",
		{Repo: "o/r", Thread: "7"}:       "--repo o/r --thread 7 --once",
		{DryRun: true, Repo: "o/r"}:      "--dry-run --repo o/r",
		{DryRun: true, Thread: "12"}:     "--dry-run --thread 12",
		{Repo: "", Thread: ""}:           "--once",
		{IgnorePause: true, Thread: "3"}: "--ignore-pause --thread 3 --once",
	} {
		if got := tail(opt); got != want {
			t.Errorf("%+v: %q, want %q", opt, got, want)
		}
	}
	args := strings.Join(CycleArgs(p, file, []box.CredentialPair{{Name: "", File: "/x"}, {Name: "provider_groq", File: "/g"}}, CycleOptions{}), " ")
	if strings.Contains(args, ":/x") || !strings.Contains(args, "--property=LoadCredentialEncrypted=provider_groq:/g --property=SupplementaryGroups=") {
		t.Errorf("providers: %s", args)
	}
}

func TestCyclePreconditions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ func(w *runWorld)
		want   string
	}{
		{"no deployed config", func(w *runWorld) { _ = os.Remove(w.p.ConfigDeployed) }, "the box has no deployed configuration. Run sudo abox config sync"},
		{"a deployed config that is a directory", func(w *runWorld) {
			_ = os.Remove(w.p.ConfigDeployed)
			_ = os.Mkdir(w.p.ConfigDeployed, 0o755)
		}, "the box has no deployed configuration. Run sudo abox config sync"},
		{"no wrapper", func(w *runWorld) { _ = os.Remove(filepath.Join(w.p.Tree, "bin", "agentd-wrapper")) }, "agentd is not installed. Run the installer again"},
		{"a wrapper that is not executable", func(w *runWorld) {
			_ = os.Chmod(filepath.Join(w.p.Tree, "bin", "agentd-wrapper"), 0o644)
		}, "agentd is not installed. Run the installer again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRunWorld(t)
			tc.break_(w)
			_, err := w.cycle(CycleOptions{})
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if len(w.run.Calls()) != 0 || w.out.Len() != 0 {
				t.Errorf("ran or printed: %q %q", w.run.Calls(), w.out.String())
			}
		})
	}
	// no GitHub credential is needed: the cycle reaches GitHub through agentd's bindings
	w := newRunWorld(t)
	_ = os.Remove(filepath.Join(w.p.Credstore, box.CredentialFile("github_token")))
	if code, err := w.cycle(CycleOptions{}); err != nil || code != 0 {
		t.Fatalf("without a GitHub token: %d %v", code, err)
	}
	if strings.Contains(w.calls()[0], "github_token") {
		t.Errorf("calls: %q", w.calls())
	}
}

// A dry run on a paused box would wait until resumed, so it is refused before the unit.
func TestCycleDryRunOnAPausedBoxIsRefused(t *testing.T) {
	want := func(w *runWorld) string {
		return "the box is on standby (" + w.p.Paused + "), so a dry run would wait until it ends: add --ignore-pause"
	}
	for _, tc := range []struct {
		name  string
		pause func(w *runWorld)
	}{
		{"the pause file", func(w *runWorld) { w.write(w.p.Paused, "", 0o644) }},
		{"a pause directory (agentd's existsSync)", func(w *runWorld) {
			if err := os.MkdirAll(w.p.Paused, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link to a file", func(w *runWorld) {
			w.write(filepath.Join(w.root, "elsewhere"), "", 0o644)
			if err := os.Symlink(filepath.Join(w.root, "elsewhere"), w.p.Paused); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRunWorld(t)
			tc.pause(w)
			for _, opt := range []CycleOptions{{DryRun: true}, {DryRun: true, Repo: "o/r", Thread: "4"}} {
				w.out.Reset()
				_, err := w.cycle(opt)
				if err == nil || err.Error() != want(w) {
					t.Fatalf("%+v: err %v, want %q", opt, err, want(w))
				}
				if len(w.run.Calls()) != 0 || w.out.Len() != 0 {
					t.Errorf("%+v: ran or printed: %q %q", opt, w.run.Calls(), w.out.String())
				}
			}
		})
	}
	w := newRunWorld(t)
	w.write(w.p.Paused, "", 0o644)
	_ = os.Remove(w.p.ConfigDeployed)
	if _, err := w.cycle(CycleOptions{DryRun: true}); err == nil || err.Error() != "the box has no deployed configuration. Run sudo abox config sync" {
		t.Fatalf("a paused box without a deployed config: %v", err)
	}
	for _, tc := range []struct {
		opt  CycleOptions
		tail string
	}{
		{CycleOptions{DryRun: true, IgnorePause: true}, "agentd-wrapper --dry-run --ignore-pause"},
		{CycleOptions{}, "agentd-wrapper --once"},
	} {
		w := newRunWorld(t)
		w.write(w.p.Paused, "", 0o644)
		if code, err := w.cycle(tc.opt); err != nil || code != 0 {
			t.Fatalf("%+v: %d %v", tc.opt, code, err)
		}
		if calls := w.calls(); len(calls) != 1 || !strings.HasSuffix(calls[0], tc.tail) {
			t.Errorf("%+v: calls %q", tc.opt, calls)
		}
	}
	// a dangling link is no pause file (existsSync follows it)
	for _, tc := range []string{"dangling link", "no file"} {
		w := newRunWorld(t)
		if tc == "dangling link" {
			if err := os.Symlink(filepath.Join(w.root, "nowhere"), w.p.Paused); err != nil {
				t.Fatal(err)
			}
		}
		if code, err := w.cycle(CycleOptions{DryRun: true}); err != nil || code != 0 || len(w.run.Calls()) != 1 {
			t.Fatalf("%s: %d %v %q", tc, code, err, w.run.Calls())
		}
	}
}

func TestCycleProvidersComeFromTheDeployedConfig(t *testing.T) {
	w := newRunWorld(t)
	w.write(w.p.ConfigDeployed, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "small": "groq/s"}}}}`, 0o644)
	w.write(filepath.Join(w.root, "home", "tester", ".abox", "config.json"), `{"extensions": {"opencode": {"models": {"default": "anthropic/x"}}}}`, 0o600)
	w.write(filepath.Join(w.p.Credstore, box.CredentialFile("provider_anthropic")), "sealed\n", 0o600)
	w.env["ABOX_ADMIN_HOME"] = filepath.Join(w.root, "home", "tester")
	if _, err := w.cycle(CycleOptions{}); err != nil {
		t.Fatal(err)
	}
	call := w.calls()[0]
	if !strings.Contains(call, "LoadCredentialEncrypted=provider_deepseek:") || strings.Contains(call, "provider_groq") || strings.Contains(call, "provider_anthropic") {
		t.Errorf("providers: %s", call)
	}

	// another harness's own models' keys too (agentd's unit loads every harness's)
	w = newRunWorld(t)
	w.write(w.p.ConfigDeployed, `{"harness": "opencode", "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}},
		"claude-code": {"models": {"default": "anthropic/y"}}}}`, 0o644)
	w.write(filepath.Join(w.p.Credstore, box.CredentialFile("provider_anthropic")), "sealed\n", 0o600)
	if _, err := w.cycle(CycleOptions{}); err != nil {
		t.Fatal(err)
	}
	if call := w.calls()[0]; !strings.Contains(call, "LoadCredentialEncrypted=provider_deepseek:") || !strings.Contains(call, "LoadCredentialEncrypted=provider_anthropic:") {
		t.Errorf("two harnesses' providers: %s", call)
	}

	// a deployed config that is not JSON loads no provider's key, not even the admin's
	w = newRunWorld(t)
	w.write(w.p.ConfigDeployed, "not json\n", 0o644)
	w.write(filepath.Join(w.root, "home", "tester", ".abox", "config.json"), runConfig, 0o600)
	w.env["ABOX_ADMIN_HOME"] = filepath.Join(w.root, "home", "tester")
	if _, err := w.cycle(CycleOptions{}); err != nil {
		t.Fatal(err)
	}
	if call := w.calls()[0]; strings.Contains(call, "provider_") {
		t.Errorf("an invalid config loaded a provider: %s", call)
	}
}

func TestCycleExitStatusIsTheUnits(t *testing.T) {
	w := newRunWorld(t)
	w.run = &systest.FakeRunner{}
	w.run.On("systemd-run").Exits(3)
	if code, err := w.cycle(CycleOptions{}); err != nil || code != 3 {
		t.Errorf("exit 3: %d %v", code, err)
	}
	w.run = &systest.FakeRunner{}
	w.run.On("systemd-run").Killed("interrupt")
	if code, err := w.cycle(CycleOptions{}); err != nil || code != 130 {
		t.Errorf("interrupted: %d %v", code, err)
	}
	w.run = &systest.FakeRunner{}
	w.run.On("systemd-run").Fails(sys.ErrNotFound)
	if _, err := w.cycle(CycleOptions{}); err == nil {
		t.Error("a missing systemd-run is an error")
	}
}

func TestCycleArgvHoldsNoSecret(t *testing.T) {
	w := newRunWorld(t)
	for _, name := range []string{"github_token", "opencode_server_password", "provider_deepseek"} {
		w.write(filepath.Join(w.p.Credstore, box.CredentialFile(name)), "the-value-of-"+name+"\n", 0o600)
	}
	if _, err := w.cycle(CycleOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range w.run.Recorded() {
		if strings.Contains(c.Cmd.Describe(), "the-value-of-") || len(c.Cmd.SecretEnv) != 0 {
			t.Errorf("a credential's value reached the call: %s", c.Cmd.Describe())
		}
	}
}

func TestCycleHandsTheUnitOurInput(t *testing.T) {
	w := newRunWorld(t)
	s := sys.Session{In: strings.NewReader("typed\n"), Out: &w.out, Err: &w.err, Getenv: func(k string) string { return w.env[k] },
		FS: sys.OSFS{NoSync: true}, Runner: w.run}
	if _, err := Cycle(context.Background(), s, w.p, false, CycleOptions{}); err != nil {
		t.Fatal(err)
	}
	if rec := w.run.Recorded(); len(rec) != 1 || string(rec[0].Stdin) != "typed\n" {
		t.Errorf("the unit's input: %+v", rec)
	}
}

func TestCycleInterruptedExits130(t *testing.T) {
	w := newRunWorld(t)
	w.run = &systest.FakeRunner{}
	w.run.On("systemd-run").Fails(fmt.Errorf("systemd-run: stopped: %w", context.Canceled))
	if code, err := w.cycle(CycleOptions{}); err != nil || code != 130 {
		t.Errorf("interrupted: %d %v", code, err)
	}
}

func TestDeployedConfigError(t *testing.T) {
	w := newRunWorld(t)
	if err := DeployedConfigError(sys.OSFS{NoSync: true}, w.p); err != nil {
		t.Errorf("valid: %v", err)
	}
	w.write(w.p.ConfigDeployed, "[1]\n", 0o644)
	if err := DeployedConfigError(sys.OSFS{NoSync: true}, w.p); err != nil {
		t.Errorf("an array is JSON: %v", err)
	}
	w.write(w.p.ConfigDeployed, "{not json\n", 0o644)
	want := "the deployed configuration " + w.p.ConfigDeployed + " is not JSON. Run sudo abox config sync"
	if err := DeployedConfigError(sys.OSFS{NoSync: true}, w.p); err == nil || err.Error() != want {
		t.Errorf("invalid: %v", err)
	}
	_ = os.Remove(w.p.ConfigDeployed)
	if err := DeployedConfigError(sys.OSFS{NoSync: true}, w.p); err != nil {
		t.Errorf("missing: %v", err)
	}
}

// The cycle loads no GitHub credential and names no broker: it is in the contracts' socket groups.
func TestCycleArgsHoldNoGitHubCredentialAndAreInTheProvidersGroups(t *testing.T) {
	p, _ := box.PathsFromEnv(func(string) string { return "" }, nil)
	file := func(name string) string { return "/c/" + name }
	args := strings.Join(CycleArgs(p, file, nil, CycleOptions{}), " ")
	// agentd holds no OpenCode server password (the harness's socket, agent-harness@1, in its group)
	if strings.Contains(args, "opencode_server_password") || strings.Contains(args, "OPENCODE_") {
		t.Errorf("the cycle loads the OpenCode server's password or variables: %s", args)
	}
	for _, want := range []string{"--property=PrivateTmp=yes ", "--property=SupplementaryGroups=abox-trigger-1 abox-repo-host-1 abox-agent-harness-1", "ABOX_SVC_DIR=/run/abox-svc "} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in %s", want, args)
		}
	}
	for _, auth := range []string{"app", "token"} {
		w := newRunWorld(t)
		config, _ := os.ReadFile(w.p.ConfigDeployed)
		w.write(w.p.ConfigDeployed, strings.Replace(string(config), "{", `{"extensions": {"github": {"auth": "`+auth+`"}},`, 1), 0o644)
		if code, err := w.cycle(CycleOptions{}); err != nil || code != 0 {
			t.Fatalf("%s: %d %v", auth, code, err)
		}
		call := strings.Join(w.calls(), "\n")
		for _, banned := range []string{"github_token", "github_app_key", "ABOX_GITHUB_APP_SOCKET", "--unit="} {
			if strings.Contains(call, banned) {
				t.Errorf("%s: %q in %s", auth, banned, call)
			}
		}
		if !strings.Contains(call, "--property=SupplementaryGroups=abox-trigger-1 abox-repo-host-1") || strings.Contains(call, "abox-bind") ||
			!strings.Contains(call, "ABOX_SVC_DIR=<ROOT>/run/abox-svc ") {
			t.Errorf("%s: not in the providers' groups: %s", auth, call)
		}
	}
}
