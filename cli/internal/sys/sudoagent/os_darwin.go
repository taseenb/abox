//go:build darwin

package sudoagent

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerUID is the uid of the process at the other end (LOCAL_PEERCRED).
func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var inner error
	if err := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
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

// harden: no core file, no debugger attaches. Each is best effort: a refused protection is no reason to stop
// remembering (docs/security.md). No mlockall: with MCL_FUTURE the Go runtime's later mappings can fail past
// RLIMIT_MEMLOCK. The passwords' own region is locked instead (lockMem), and macOS encrypts its swap.
func harden() {
	_ = unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{})
	_ = unix.PtraceDenyAttach()
}

// lockMem keeps the passwords' region out of swap (mlock). Best effort: false when the system refuses the lock, and
// the agent remembers anyway (macOS encrypts its swap).
func lockMem(b []byte) bool { return unix.Mlock(b) == nil }
