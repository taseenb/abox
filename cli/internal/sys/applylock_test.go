package sys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Inherited says whether the lock was handed down by a parent (its descriptor) rather than taken.
func (l *ApplyLock) Inherited() bool { return l != nil && l.inherited }

func applyLockHelper(dir string) {
	l, err := AcquireApplyLock(context.Background(), dir, os.Getenv, 0)
	if err != nil {
		fmt.Println("busy:", err)
		os.Exit(1)
	}
	fmt.Println("held, inherited:", l.Inherited())
	l.Release()
	os.Exit(0)
}

func fastPoll(t *testing.T) {
	old := applyLockPoll
	applyLockPoll = 10 * time.Millisecond
	t.Cleanup(func() { applyLockPoll = old })
}

func TestTheApplyLockIsOneHolderAtATime(t *testing.T) {
	fastPoll(t)
	dir := t.TempDir()
	none := func(string) string { return "" }
	first, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = AcquireApplyLock(context.Background(), dir, none, 150*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "is changing this box, and abox waited 0s. Try again when it has finished") {
		t.Fatalf("a second writer: %v", err)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatal("the second writer did not wait")
	}
	go func() { time.Sleep(50 * time.Millisecond); first.Release() }()
	second, err := AcquireApplyLock(context.Background(), dir, none, 2*time.Second)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	second.Release()
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the lock left a file: %v", entries)
	}
	ctx, cancel := context.WithCancel(context.Background())
	held, _ := AcquireApplyLock(context.Background(), dir, none, 0)
	defer held.Release()
	cancel()
	if _, err := AcquireApplyLock(ctx, dir, none, time.Minute); err != context.Canceled {
		t.Fatalf("a cancelled wait: %v", err)
	}
}

func TestAChildHoldsItsParentsApplyLock(t *testing.T) {
	dir := t.TempDir()
	parent, err := AcquireApplyLock(context.Background(), dir, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Release()
	f, env := parent.Child()
	child := func(c Cmd) Result {
		c.Name = os.Args[0]
		c.Env = append(c.Env, "ABOX_APPLY_LOCK_HELPER="+dir)
		res, err := OSRunner{}.Run(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := child(Cmd{ExtraFiles: []*os.File{f}, Env: []string{env}}); !res.OK() || strings.TrimSpace(string(res.Stdout)) != "held, inherited: true" {
		t.Fatalf("the child with the descriptor: %d %s %s", res.ExitCode, res.Stdout, res.Stderr)
	}
	if res := child(Cmd{}); res.OK() || !strings.HasPrefix(string(res.Stdout), "busy:") {
		t.Fatalf("a child without it: %d %s", res.ExitCode, res.Stdout)
	}
	other := t.TempDir()
	o, err := os.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if res := child(Cmd{ExtraFiles: []*os.File{o}, Env: []string{env}}); res.OK() {
		t.Fatalf("another directory's descriptor took the lock: %s", res.Stdout)
	}
}

// A child forked meanwhile shares the lock's open file until its exec (a dup is the same): Release still lets it go.
func TestAReleasedApplyLockIsFreeWhileACopyOfItsFileIsOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	none := func(string) string { return "" }
	l, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(l.f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	l.Release()
	again, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatalf("after Release, another writer: %v; want the lock free at once", err)
	}
	again.Release()
}

// An inherited lock is the parent's open file (Child): its Release leaves the parent's lock held.
func TestAnInheritedApplyLocksReleaseLeavesTheParentsLockHeld(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	none := func(string) string { return "" }
	parent, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Release()
	fd, err := syscall.Dup(int(parent.f.Fd())) // the child's copy; the inherited lock's Release closes it
	if err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == ApplyLockFDEnv {
			return strconv.Itoa(fd)
		}
		return ""
	}
	child, err := AcquireApplyLock(context.Background(), dir, env, 0)
	if err != nil {
		t.Fatalf("the child with the descriptor: %v", err)
	}
	if !child.Inherited() {
		child.Release()
		t.Fatal("the child's lock is not inherited")
	}
	child.Release()
	if other, err := AcquireApplyLock(context.Background(), dir, none, 0); !errors.Is(err, ErrApplyBusy) {
		other.Release()
		t.Fatalf("after the inherited lock's Release, another writer: %v; want the parent's lock held", err)
	}
}

// A lock handed out through Child is shared with the installer (and an orphan of a timed-out one): Release leaves it
// held while the installer's copy of the file is open.
func TestAHandedApplyLockStaysHeldAtReleaseWhileTheInstallerHoldsIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	none := func(string) string { return "" }
	l, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := l.Child()
	fd, err := syscall.Dup(int(f.Fd())) // the installer's copy
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	if other, err := AcquireApplyLock(context.Background(), dir, none, 0); !errors.Is(err, ErrApplyBusy) {
		other.Release()
		_ = syscall.Close(fd)
		t.Fatalf("after a handed lock's Release, another writer: %v; want the installer's lock held", err)
	}
	_ = syscall.Close(fd)
	again, err := AcquireApplyLock(context.Background(), dir, none, 0)
	if err != nil {
		t.Fatalf("once the installer's copy is closed: %v", err)
	}
	again.Release()
}

// A descriptor that is not the lock (the variable outlived it) is never wrapped: the GC would close it later.
func TestAnInheritedDescriptorOnAnotherFileIsLeftOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	other, err := os.Create(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	before, err := other.Stat()
	if err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == ApplyLockFDEnv {
			return strconv.Itoa(int(other.Fd()))
		}
		return ""
	}
	l, err := AcquireApplyLock(context.Background(), dir, env, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if l.Inherited() {
		t.Fatal("another file's descriptor was taken for the lock")
	}
	for range 20 { // a dropped wrapper's finalizer runs after a GC, on its own goroutine
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if after, err := other.Stat(); err != nil || !os.SameFile(before, after) {
		t.Fatalf("the other file's descriptor after a GC: %v; want it open on the same file", err)
	}
	if _, err := other.WriteString("still mine"); err != nil {
		t.Fatalf("the other file after a GC: %v", err)
	}
}

func TestTheHolderComesFromProcLocks(t *testing.T) {
	locks := "1: POSIX  ADVISORY  WRITE 900 08:01:5 0 EOF\n" +
		"2: FLOCK  ADVISORY  WRITE 1234 fd:00:131074 0 EOF\n" +
		"2: -> FLOCK  ADVISORY  WRITE 999 fd:00:131074 0 EOF\n"
	if pid := holderIn(locks, 131074); pid != 1234 {
		t.Fatalf("pid %d", pid)
	}
	if pid := holderIn(locks, 5); pid != 0 {
		t.Fatalf("a POSIX lock is not ours: %d", pid)
	}
}
