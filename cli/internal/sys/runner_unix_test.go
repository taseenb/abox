//go:build unix

package sys

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

func shell(script string) Cmd { return Cmd{Name: "sh", Args: []string{"-c", script}} }

func TestRunCapturesOutputAndAnExitCodeIsNotAnError(t *testing.T) {
	res, err := OSRunner{}.Run(context.Background(), shell("echo out; echo err >&2; exit 3"))
	if err != nil {
		t.Fatalf("a non-zero exit is a normal result, got %v", err)
	}
	if res.ExitCode != 3 || res.OK() || string(res.Stdout) != "out\n" || string(res.Stderr) != "err\n" {
		t.Fatalf("%+v", res)
	}
	if res, err := (OSRunner{}).Run(context.Background(), shell("true")); err != nil || !res.OK() {
		t.Fatalf("true: %+v %v", res, err)
	}
}

func TestWritersReceiveTheOutputInsteadOfTheResult(t *testing.T) {
	var out, errOut bytes.Buffer
	c := shell("echo out; echo err >&2")
	c.Stdout, c.Stderr = &out, &errOut
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || out.String() != "out\n" || errOut.String() != "err\n" || res.Stdout != nil || res.Stderr != nil {
		t.Fatalf("out %q err %q res %+v err %v", out.String(), errOut.String(), res, err)
	}
}

func TestAMissingToolIsNamed(t *testing.T) {
	_, err := OSRunner{}.Run(context.Background(), Cmd{Name: "abox-no-such-tool-xyz"})
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "abox-no-such-tool-xyz") {
		t.Fatalf("%v", err)
	}
}

func TestTheToolIsFoundOnThePathOfTheChildEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fakecmd"), []byte("#!/bin/sh\necho stub \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := Cmd{Name: "fakecmd", Args: []string{"arg"}, Env: []string{"PATH=" + dir + ":" + os.Getenv("PATH")}}
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || string(res.Stdout) != "stub arg\n" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := (OSRunner{}).Run(context.Background(), Cmd{Name: "fakecmd"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("our own PATH does not have it: %v", err)
	}
}

func TestASecretGoesInOnStdinAndNotInTheArguments(t *testing.T) {
	c := Cmd{Name: "cat", Stdin: secret.FromString("ghp_token").Reader()}
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || string(res.Stdout) != "ghp_token" {
		t.Fatalf("%+v %v", res, err)
	}
	if strings.Contains(c.Describe(), "ghp_") {
		t.Fatal("Describe must hold the name and arguments only")
	}
}

func TestEnvironmentPolicy(t *testing.T) {
	t.Setenv("ABOX_TEST_INHERITED", "yes")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "do-not-leak")
	show := `printf '%s|%s|%s|%s' "${ABOX_TEST_INHERITED-unset}" "${AWS_SECRET_ACCESS_KEY-unset}" "${ADDED-unset}" "${TOKEN-unset}"`
	run := func(c Cmd) string {
		t.Helper()
		res, err := OSRunner{}.Run(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		return string(res.Stdout)
	}
	inherit := shell(show)
	inherit.Env = []string{"ADDED=1"}
	if got := run(inherit); got != "yes|do-not-leak|1|unset" {
		t.Errorf("default: the environment is inherited, Env added: %q", got)
	}
	clean := shell(show)
	clean.CleanEnv = true
	clean.Env = []string{"ADDED=1"}
	if got := run(clean); got != "unset|unset|1|unset" {
		t.Errorf("CleanEnv keeps only the allow-list and Env: %q", got)
	}
	withSecret := shell(show)
	withSecret.SecretEnv = map[string]secret.Secret{"TOKEN": secret.FromString("tok123")}
	if got := run(withSecret); got != "unset|unset|unset|tok123" {
		t.Errorf("a child with a secret does not inherit the rest: %q", got)
	}
	broken := Cmd{Name: "abox-no-such-tool-xyz", SecretEnv: map[string]secret.Secret{"TOKEN": secret.FromString("tok123")}}
	_, err := OSRunner{}.Run(context.Background(), broken)
	if err == nil || strings.Contains(err.Error(), "tok123") || strings.Contains(broken.Describe(), "tok123") {
		t.Fatalf("%v", err)
	}
}

// A malformed Env entry refuses the command; the message does not repeat it (it may be a value put there by mistake).
func TestAMalformedEnvEntryRefusesTheCommand(t *testing.T) {
	for _, bad := range [][]string{{"NOVALUE"}, {"=x"}, {"A=1", "hunter2"}} {
		c := shell("true")
		c.Env = bad
		_, err := OSRunner{}.Run(context.Background(), c)
		if err == nil || !strings.Contains(err.Error(), "is not KEY=VALUE") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	c := shell("true")
	c.SecretEnv = map[string]secret.Secret{"A=B": secret.FromString("x")}
	if _, err := (OSRunner{}).Run(context.Background(), c); err == nil {
		t.Error("a secret variable with no valid name was set")
	}
	c = shell(`printf '%s' "$EMPTY"`)
	c.Env = []string{"EMPTY="}
	if res, err := (OSRunner{}).Run(context.Background(), c); err != nil || len(res.Stdout) != 0 {
		t.Errorf("an empty value is a value: %v", err)
	}
}

func TestATimeoutStopsTheProcess(t *testing.T) {
	c := shell("sleep 30")
	c.Timeout = 200 * time.Millisecond
	start := time.Now()
	res, err := OSRunner{}.Run(context.Background(), c)
	if !errors.Is(err, context.DeadlineExceeded) || res.Signal == "" || time.Since(start) > 10*time.Second {
		t.Fatalf("%+v %v after %v", res, err, time.Since(start))
	}
}

func TestCancellingTheContextStopsTheProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	_, err := OSRunner{}.Run(ctx, shell("sleep 30"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}

func TestAProcessGroupLeavesNothingBehind(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	c := shell(`sleep 30 & echo $! > "` + pidFile + `"; wait`)
	c.Timeout = 400 * time.Millisecond
	c.NewProcessGroup = true
	if _, err := (OSRunner{}).Run(context.Background(), c); err == nil {
		t.Fatal("the timeout is an error")
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return // the grandchild is gone
		}
	}
	t.Fatalf("the grandchild %d survived the timeout of its process group", pid)
}

func TestStartSignalWait(t *testing.T) {
	p, err := OSRunner{}.Start(context.Background(), shell("sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Pid() <= 0 {
		t.Fatal("no pid")
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	res, err := p.Wait()
	if err != nil || res.ExitCode != -1 || res.Signal == "" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestDirIsHonoured(t *testing.T) {
	dir := t.TempDir()
	c := Cmd{Name: "pwd", Dir: dir}
	res, err := OSRunner{}.Run(context.Background(), c)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(res.Stdout)))
	want, _ := filepath.EvalSymlinks(dir)
	if err != nil || got != want {
		t.Fatalf("%q != %q (%v)", got, want, err)
	}
}

// Debian's dash forks `sleep`, so after a timeout the sleep keeps the output pipes: they must not hold Wait.
func TestAGrandchildHoldingThePipesDoesNotHoldBackATimeout(t *testing.T) {
	c := shell("sleep 12 & wait")
	c.Timeout = 200 * time.Millisecond
	start := time.Now()
	res, err := OSRunner{}.Run(context.Background(), c)
	if !errors.Is(err, context.DeadlineExceeded) || res.Signal == "" || time.Since(start) > 6*time.Second {
		t.Fatalf("%+v %v after %v", res, err, time.Since(start))
	}
}

func TestAGrandchildHoldingThePipesDoesNotHoldBackASuccessfulCommand(t *testing.T) {
	start := time.Now()
	res, err := OSRunner{}.Run(context.Background(), shell("sleep 12 & echo done"))
	if err != nil || string(res.Stdout) != "done\n" || !res.OK() || time.Since(start) > 6*time.Second {
		t.Fatalf("%+v %v after %v", res, err, time.Since(start))
	}
}

func TestKeepEnvAndUnset(t *testing.T) {
	t.Setenv("ABOX_TEST_INHERITED", "yes")
	t.Setenv("CREDENTIALS_DIRECTORY", "/run/credentials/x")
	c := shell(`printf '%s|%s|%s' "${ABOX_TEST_INHERITED-unset}" "${CREDENTIALS_DIRECTORY-unset}" "${TOKEN-unset}"`)
	c.SecretEnv = map[string]secret.Secret{"TOKEN": secret.FromString("tok123")}
	c.KeepEnv = true
	c.Unset = []string{"CREDENTIALS_DIRECTORY"}
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || string(res.Stdout) != "yes|unset|tok123" {
		t.Fatalf("%q %v", res.Stdout, err)
	}
}

func TestEmptyEnvIsEnvMinusI(t *testing.T) {
	t.Setenv("ABOX_TEST_INHERITED", "yes")
	c := Cmd{Name: "/bin/sh", Args: []string{"-c", `printf '%s|%s|%s' "${ABOX_TEST_INHERITED-unset}" "${HOME-unset}" "${ADDED-unset}"`}, EmptyEnv: true, Env: []string{"ADDED=1"}}
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || string(res.Stdout) != "unset|unset|1" {
		t.Fatalf("%q %v", res.Stdout, err)
	}
}
