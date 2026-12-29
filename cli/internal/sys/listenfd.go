package sys

import (
	"fmt"
	"net"
	"os"
	"strconv"
)

// SocketService is a service whose loopback port root's systemd holds in a socket unit and hands to it as fd 3
// (systemd's LISTEN_FDS protocol). No other account can take the port while the service restarts or is down: the port is
// never free, and the service never binds it itself.
type SocketService struct{ Service, Socket, Addr string }

// listenFD is the first socket systemd hands on (SD_LISTEN_FDS_START).
const listenFD = 3

// Listener is the listener systemd handed this process, with systemd's variables cleared so no child sees them. Without
// one, or with one that is not TCP on u.Addr, it is an error, and the service does not start.
func (u SocketService) Listener() (net.Listener, error) {
	ln, err := u.inherited(os.Getenv, os.Getpid(), listenFD)
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(name)
	}
	return ln, err
}

func (u SocketService) inherited(getenv func(string) string, pid int, fd uintptr) (net.Listener, error) {
	if getenv("LISTEN_PID") != strconv.Itoa(pid) || getenv("LISTEN_FDS") != "1" {
		return nil, fmt.Errorf("systemd handed this process no socket. It runs only in its unit, %s, whose port %s holds. Run sudo abox doctor to check it", u.Service, u.Socket)
	}
	f := os.NewFile(fd, u.Socket)
	if f == nil {
		return nil, fmt.Errorf("fd %d is not open. Run sudo abox doctor to check %s", fd, u.Socket)
	}
	ln, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		return nil, fmt.Errorf("fd %d is not a listening socket: %w. Run sudo abox doctor to check %s", fd, err, u.Socket)
	}
	if err := u.check(ln); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func (u SocketService) check(ln net.Listener) error {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return fmt.Errorf("the socket systemd handed %s is %s, not TCP on %s. Check %s, then run sudo abox upgrade", u.Service, ln.Addr().Network(), u.Addr, u.Socket)
	}
	if addr.String() != u.Addr {
		return fmt.Errorf("the socket systemd handed %s is on %s, not %s. Check %s, then run sudo abox upgrade", u.Service, addr, u.Addr, u.Socket)
	}
	return nil
}
