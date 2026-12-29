package sys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ApplyLockFDEnv names the descriptor a child inherits its parent's apply lock on (same open file: flock succeeds).
const ApplyLockFDEnv = "ABOX_APPLY_LOCK_FD"

// ApplyLock is an exclusive flock on /etc/abox itself, held by every manifest writer (no lock file appears).
type ApplyLock struct {
	f         *os.File
	inherited bool
	handed    bool // Child gave the file to a child (the upgrade's installer), which shares it
}

var procLocks = "/proc/locks"

var applyLockPoll = 200 * time.Millisecond

func AcquireApplyLock(ctx context.Context, dir string, getenv func(string) string, wait time.Duration) (*ApplyLock, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	want, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot lock %s: %w", dir, err)
	}
	if s := getenv(ApplyLockFDEnv); s != "" {
		if fd, err := strconv.Atoi(s); err == nil && fd > 2 && openOn(fd, want) {
			if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
				syscall.CloseOnExec(fd) // this process's own children get it only through Child
				return &ApplyLock{f: os.NewFile(uintptr(fd), dir), inherited: true}, nil
			}
		}
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot lock %s: %w", dir, err)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &ApplyLock{f: f}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("cannot lock %s: %w", dir, err)
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, applyBusy(want, wait)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(applyLockPoll):
		}
	}
}

// openOn says whether fd is open on want, read before any os.NewFile: a wrapper dropped on a mismatch would close the
// fd when the GC finalizes it, and the fd may be another file of this process by then.
func openOn(fd int, want os.FileInfo) bool {
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil {
		return false
	}
	w, ok := want.Sys().(*syscall.Stat_t)
	return ok && st.Dev == w.Dev && st.Ino == w.Ino
}

// ErrApplyBusy: another abox holds the apply lock (errors.Is).
var ErrApplyBusy = errors.New("the apply lock is held")

type busyError struct{ msg string }

func (b busyError) Error() string { return b.msg }
func (b busyError) Unwrap() error { return ErrApplyBusy }

func applyBusy(dir os.FileInfo, waited time.Duration) error {
	who := "another abox"
	if pid := flockHolder(dir); pid > 0 {
		who = fmt.Sprintf("another abox (pid %d", pid)
		if cmd := processCommand(pid); cmd != "" {
			who += ": " + cmd
		}
		who += ")"
	}
	return busyError{fmt.Sprintf("%s is changing this box, and abox waited %s. Try again when it has finished", who, waited.Round(time.Second))}
}

func flockHolder(info os.FileInfo) int {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	data, err := os.ReadFile(procLocks)
	if err != nil {
		return 0
	}
	return holderIn(string(data), uint64(st.Ino))
}

func holderIn(locks string, ino uint64) int {
	for _, line := range strings.Split(locks, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[1] != "FLOCK" || f[3] != "WRITE" {
			continue
		}
		parts := strings.Split(f[5], ":")
		if len(parts) != 3 || parts[2] != strconv.FormatUint(ino, 10) {
			continue
		}
		if pid, err := strconv.Atoi(f[4]); err == nil {
			return pid
		}
	}
	return 0
}

func processCommand(pid int) string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
}

func (l *ApplyLock) Child() (f *os.File, env string) {
	if l == nil || l.f == nil {
		return nil, ""
	}
	l.handed = true
	return l.f, ApplyLockFDEnv + "=3"
}

// Release unlocks before it closes: a child forked meanwhile (os/exec) shares the file until its exec, and would
// otherwise hold the lock until then. A lock shared on purpose only closes, as an unlock would free it for the others
// too: an inherited one (the file is the parent's) and one handed out through Child (the installer, or an orphan of a
// timed-out one, still holds it).
func (l *ApplyLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	if !l.inherited && !l.handed {
		_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	}
	_ = l.f.Close()
	l.f = nil
}
