//go:build unix

package sys

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The script's argv, environment and exit code must be the child's: exec replaces the process.
func TestOSExecerReplacesTheProcess(t *testing.T) {
	if path := os.Getenv("ABOX_TEST_EXEC_TARGET"); path != "" {
		err := OSExecer{}.Exec(path, []string{"config", "show", "--deployed", "a b", "$(touch x)"})
		os.Stderr.WriteString("exec returned: " + err.Error() + "\n")
		os.Exit(99)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "abox")
	out := filepath.Join(dir, "seen")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|' \"$0\" \"$@\" > \""+out+"\"\nprintf '%s' \"$ABOX_SEEN\" >> \""+out+"\"\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOSExecerReplacesTheProcess$")
	cmd.Env = append(os.Environ(), "ABOX_TEST_EXEC_TARGET="+script, "ABOX_SEEN=kept")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 7 {
		t.Fatalf("want the script's exit code 7, got %v (stderr %q)", err, stderr.String())
	}
	seen, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := script + "|config|show|--deployed|a b|$(touch x)|kept"; string(seen) != want {
		t.Fatalf("the script saw %q, want %q", seen, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Fatal("an argument was run by a shell")
	}
}

func TestOSExecerReportsWhatCannotRun(t *testing.T) {
	if err := (OSExecer{}).Exec(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("exec of a missing file returned no error")
	}
}

func TestMergeEnvExtraWins(t *testing.T) {
	got := mergeEnv([]string{"A=1", "ABOX_UPGRADE_HANDOVER=", "B=2"}, []string{"ABOX_UPGRADE_HANDOVER=1", "C=3"})
	want := "A=1 B=2 ABOX_UPGRADE_HANDOVER=1 C=3"
	if strings.Join(got, " ") != want {
		t.Errorf("%v, want %s", got, want)
	}
	if base := []string{"A=1"}; len(mergeEnv(base, nil)) != 1 {
		t.Error("no extra changed the environment")
	}
}
