//go:build unix

package sys

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestHelperHoldsAnAptLock is a child helper (ABOX_HOLD_LOCK=PATH): it holds apt's lock until its stdin closes.
func TestHelperHoldsAnAptLock(t *testing.T) {
	path := os.Getenv("ABOX_HOLD_LOCK")
	if path == "" {
		t.Skip("a helper for TestAptBusySeesAnotherProcesssLock")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		os.Exit(2)
	}
	lk := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &lk); err != nil {
		os.Exit(3)
	}
	_, _ = os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestAptBusySeesAnotherProcesssLock(t *testing.T) {
	root := t.TempDir()
	for _, lock := range AptLocks {
		if err := os.MkdirAll(filepath.Dir(root+lock), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, busy := AptBusy(root); busy {
		t.Fatal("no lock file at all is busy")
	}
	frontend, dpkg := root+AptLocks[0], root+AptLocks[1]
	for _, p := range []string{frontend, dpkg} {
		if err := os.WriteFile(p, nil, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if _, busy := AptBusy(root); busy {
		t.Fatal("free lock files are busy")
	}
	// the frontend lock a link to dpkg's: a probe that followed it would name the frontend
	if err := os.Remove(frontend); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dpkg, frontend); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsAnAptLock$")
	cmd.Env = append(os.Environ(), "ABOX_HOLD_LOCK="+dpkg)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "held\n" {
		t.Fatalf("the helper did not take the lock: %q", line)
	}
	h, busy := AptBusy(root)
	if !busy || h.Lock != dpkg || h.Pid != cmd.Process.Pid {
		t.Fatalf("%+v %v, want %s held by %d", h, busy, dpkg, cmd.Process.Pid)
	}
	if !strings.HasPrefix(h.String(), dpkg+" is held by ") || !strings.Contains(h.String(), "pid ") && !strings.Contains(h.String(), "process ") {
		t.Errorf("%q", h.String())
	}
	if h2, busy := AptBusy(root); !busy || h2.Pid != h.Pid {
		t.Errorf("a second probe: %+v %v", h2, busy)
	}

	_ = stdin.Close()
	_ = cmd.Wait()
	if _, busy := AptBusy(root); busy {
		t.Error("a free lock reads as busy after its holder exited")
	}
}

func TestAptHolderSaysWhoHoldsIt(t *testing.T) {
	for h, want := range map[AptHolder]string{
		{Lock: "/l", Pid: 7, Name: "apt-get"}: "/l is held by apt-get (pid 7)",
		{Lock: "/l", Pid: 7}:                  "/l is held by process 7",
		{Lock: "/l"}:                          "/l is held",
	} {
		if got := h.String(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
