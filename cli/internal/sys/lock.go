package sys

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Lock is an exclusive advisory lock on a file: one holder at a time, an overlapping run refused instead of queued.
type Lock struct{ f *os.File }

// TryLock: held is false when another process holds it. A link at path is refused, never followed.
func TryLock(path string) (lock *Lock, held bool, err error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, false, err
	}
	return tryLock(f)
}

// TryLock is the package's TryLock for a file of the home, which no link leads out of.
func (h *Home) TryLock(path string) (lock *Lock, held bool, err error) {
	rel, err := h.rel(path)
	if err != nil {
		return nil, false, err
	}
	if err := h.notALink(path, rel); err != nil {
		return nil, false, err
	}
	f, err := regularLock(h.root.OpenFile(rel, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600))
	if err != nil {
		return nil, false, err
	}
	return tryLock(f)
}

func tryLock(f *os.File) (lock *Lock, held bool, err error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &Lock{f: f}, true, nil
}

func WaitLock(path string) (*Lock, error) {
	f, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

func openLockFile(path string) (*os.File, error) {
	return regularLock(os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600))
}

func regularLock(f *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", f.Name())
	}
	return f, nil
}

func (l *Lock) Record(data []byte) error {
	if l == nil || l.f == nil {
		return errors.New("the lock is not held")
	}
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(data, 0); err != nil {
		return err
	}
	return l.f.Sync()
}

func (l *Lock) Chown(uid, gid int) error {
	if l == nil || l.f == nil {
		return errors.New("the lock is not held")
	}
	return l.f.Chown(uid, gid)
}

// Release unlocks before it closes: a child forked meanwhile (os/exec) shares the file until its exec, and would
// otherwise hold the lock until then.
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
