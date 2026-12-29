//go:build unix

package sys

import (
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

var AptLocks = []string{"/var/lib/dpkg/lock-frontend", "/var/lib/dpkg/lock", "/var/lib/apt/lists/lock",
	"/var/cache/apt/archives/lock"}

type AptHolder struct {
	Lock string
	Pid  int
	Name string
}

func (h AptHolder) String() string {
	switch {
	case h.Pid > 0 && h.Name != "":
		return fmt.Sprintf("%s is held by %s (pid %d)", h.Lock, h.Name, h.Pid)
	case h.Pid > 0:
		return fmt.Sprintf("%s is held by process %d", h.Lock, h.Pid)
	}
	return h.Lock + " is held"
}

// AptBusy probes apt's lock with F_GETLK, changing nothing; an absent, non-regular or unopenable file is free.
func AptBusy(root string) (AptHolder, bool) {
	for _, lock := range AptLocks {
		path := root + lock
		pid, held := fcntlHolder(path)
		if !held {
			continue
		}
		h := AptHolder{Lock: path, Pid: pid}
		if pid > 0 {
			if comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
				h.Name = strings.TrimSpace(string(comm))
			}
		}
		return h, true
	}
	return AptHolder{}, false
}

// This process holds none of these locks, so closing the file releases nothing.
func fcntlHolder(path string) (int, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	lk := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lk); err != nil || lk.Type == syscall.F_UNLCK {
		return 0, false
	}
	return int(lk.Pid), true
}
