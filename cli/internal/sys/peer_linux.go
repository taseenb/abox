//go:build linux

package sys

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// OSPeerUnit is the systemd unit of stdin's peer (an Accept=yes socket): SO_PEERCRED's pid, then its cgroup.
func OSPeerUnit(in io.Reader) (string, error) {
	f, ok := in.(*os.File)
	if !ok {
		return "", errors.New("standard input is not a socket")
	}
	cred, err := syscall.GetsockoptUcred(int(f.Fd()), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return "", fmt.Errorf("standard input is not a UNIX socket: %w", err)
	}
	if cred.Pid <= 0 {
		return "", errors.New("the peer has no process id")
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", cred.Pid))
	if err != nil {
		return "", fmt.Errorf("cannot read the peer's cgroup: %w", err)
	}
	return UnitOfCgroup(string(data)), nil
}
