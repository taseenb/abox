//go:build linux

package sudoagent

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerUID is the uid of the process at the other end (SO_PEERCRED).
func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var inner error
	if err := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil {
			inner = e
			return
		}
		uid = int(cred.Uid)
	}); err != nil {
		return -1, err
	}
	return uid, inner
}

// harden: no core file, not dumpable (other processes of the user cannot ptrace it or read its memory through
// /proc). Each is best effort (docs/security.md). No mlockall: with MCL_FUTURE the Go runtime's later mappings can
// fail past RLIMIT_MEMLOCK. The passwords' own region is locked instead (lockMem).
func harden() {
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
	_ = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

// lockMem keeps the passwords' region out of swap (mlock) and out of a core file (MADV_DONTDUMP). Best effort: false
// when the system refuses the lock, and the agent remembers anyway.
func lockMem(b []byte) bool {
	_ = unix.Madvise(b, unix.MADV_DONTDUMP)
	return unix.Mlock(b) == nil
}
