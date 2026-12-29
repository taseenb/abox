package sys

import (
	"path/filepath"
	"syscall"
	"testing"
)

// A child forked meanwhile shares the lock's open file until its exec (a dup is the same): Release still lets it go.
func TestAReleasedLockIsFreeWhileACopyOfItsFileIsOpen(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.lock")
	l, held, err := TryLock(path)
	if err != nil || !held {
		t.Fatalf("TryLock: held %v, %v", held, err)
	}
	fd, err := syscall.Dup(int(l.f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	l.Release()
	again, held, err := TryLock(path)
	if err != nil || !held {
		t.Fatalf("after Release, TryLock: held %v, %v; want the lock free", held, err)
	}
	again.Release()
}
