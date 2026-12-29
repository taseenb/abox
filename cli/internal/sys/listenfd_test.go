package sys

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

func on(addr string) SocketService {
	return SocketService{Service: "x.service", Socket: "x.socket", Addr: addr}
}

// listenerFD opens a listener of network on addr and answers a duplicate of its fd, as systemd would hand it.
func listenerFD(t *testing.T, network, addr string) (uintptr, string) {
	t.Helper()
	ln, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var f *os.File
	switch l := ln.(type) {
	case *net.TCPListener:
		f, err = l.File()
	case *net.UnixListener:
		f, err = l.File()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f.Fd(), ln.Addr().String()
}

func systemdEnv(pid int) func(string) string {
	return func(name string) string {
		switch name {
		case "LISTEN_PID":
			return strconv.Itoa(pid)
		case "LISTEN_FDS":
			return "1"
		}
		return ""
	}
}

// The listener systemd hands in is served once it is TCP on the service's address.
func TestInheritedTakesTheSocketOnItsAddress(t *testing.T) {
	fd, addr := listenerFD(t, "tcp4", "127.0.0.1:0")
	ln, err := on(addr).inherited(systemdEnv(os.Getpid()), os.Getpid(), fd)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() != addr {
		t.Errorf("listening on %s, want %s", ln.Addr(), addr)
	}
}

// Without systemd's socket there is no listener: the port is never bound here.
func TestInheritedRefusesNoSocket(t *testing.T) {
	fd, addr := listenerFD(t, "tcp4", "127.0.0.1:0")
	for name, getenv := range map[string]func(string) string{
		"no LISTEN_FDS":   func(string) string { return "" },
		"another process": systemdEnv(os.Getpid() + 1),
		"two sockets": func(n string) string {
			return map[string]string{"LISTEN_PID": strconv.Itoa(os.Getpid()), "LISTEN_FDS": "2"}[n]
		},
	} {
		if ln, err := on(addr).inherited(getenv, os.Getpid(), fd); err == nil || !strings.Contains(err.Error(), "handed this process no socket") {
			if ln != nil {
				_ = ln.Close()
			}
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A socket on another address, or not TCP, is refused.
func TestInheritedRefusesAnotherSocket(t *testing.T) {
	fd, addr := listenerFD(t, "tcp4", "127.0.0.1:0")
	if _, err := on("127.0.0.1:49383").inherited(systemdEnv(os.Getpid()), os.Getpid(), fd); err == nil || !strings.Contains(err.Error(), "is on "+addr+", not 127.0.0.1:49383") {
		t.Errorf("another address: %v", err)
	}
	dir, err := os.MkdirTemp("/tmp", "abxg") // a short path: a unix socket's is at most 108 bytes
	if err != nil {
		t.Skip("no /tmp for a unix socket")
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := dir + "/g.sock"
	ufd, _ := listenerFD(t, "unix", sock)
	if _, err := on("127.0.0.1:49383").inherited(systemdEnv(os.Getpid()), os.Getpid(), ufd); err == nil || !strings.Contains(err.Error(), "is unix, not TCP") {
		t.Errorf("a unix socket: %v", err)
	}
}
