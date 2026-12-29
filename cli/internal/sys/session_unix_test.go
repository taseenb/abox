//go:build unix

package sys

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func getsid() (int, error) {
	sid, _, errno := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(sid), nil
}

// The test binary is its own helper child (ABOX_SESSION_HELPER=1).
func TestMain(m *testing.M) {
	if dir := os.Getenv("ABOX_APPLY_LOCK_HELPER"); dir != "" {
		applyLockHelper(dir) // applylock_test.go
	}
	if os.Getenv("ABOX_SESSION_HELPER") == "1" {
		sid, err := getsid()
		if err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Println(os.Getpid(), sid)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func sessionOf(t *testing.T, c Cmd) (pid, sid int) {
	t.Helper()
	c.Name = os.Args[0]
	c.Env = append(c.Env, "ABOX_SESSION_HELPER=1")
	res, err := OSRunner{}.Run(context.Background(), c)
	if err != nil || !res.OK() {
		t.Fatalf("%v %+v", err, res)
	}
	f := strings.Fields(string(res.Stdout))
	if len(f) != 2 {
		t.Fatalf("helper said %q", res.Stdout)
	}
	pid, _ = strconv.Atoi(f[0])
	sid, _ = strconv.Atoi(f[1])
	return pid, sid
}

// NewSession: the child has no controlling terminal and cannot reach the caller's (TIOCSTI).
func TestNewSessionMakesTheChildLeadASessionOfItsOwn(t *testing.T) {
	pid, sid := sessionOf(t, Cmd{NewSession: true})
	if pid != sid {
		t.Fatalf("under NewSession the child (pid %d) is in session %d, not its own", pid, sid)
	}
	mine, err := getsid()
	if err != nil {
		t.Fatal(err)
	}
	pid, sid = sessionOf(t, Cmd{})
	if sid != mine || pid == sid {
		t.Fatalf("without NewSession the child (pid %d, session %d) should share this session %d", pid, sid, mine)
	}
}

func TestNewSessionLeavesNothingBehind(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	c := shell(`sleep 30 & echo $! > "` + pidFile + `"; wait`)
	c.Timeout = 400 * time.Millisecond
	c.NewSession = true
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
			return
		}
	}
	t.Fatalf("the grandchild %d survived the timeout of its session", pid)
}

// Setsid and Setpgid together fail (EPERM): the two are one choice.
func TestNewSessionAndNewProcessGroupAreOneChoice(t *testing.T) {
	c := shell("true")
	c.NewSession, c.NewProcessGroup = true, true
	if _, err := (OSRunner{}).Run(context.Background(), c); err == nil || !strings.Contains(err.Error(), "NewSession") {
		t.Fatalf("%v", err)
	}
}
