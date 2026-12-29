//go:build linux

package sys

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestOSPeerUnitReadsThePeersCgroup(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := os.NewFile(uintptr(fds[0]), "a")
	b := os.NewFile(uintptr(fds[1]), "b")
	defer a.Close()
	defer b.Close()
	unit, err := OSPeerUnit(a)
	if err != nil {
		t.Fatal(err)
	}
	self, _ := os.ReadFile("/proc/self/cgroup")
	if unit != UnitOfCgroup(string(self)) {
		t.Fatalf("%q, want the test's own %q", unit, UnitOfCgroup(string(self)))
	}
	if _, err := OSPeerUnit(strings.NewReader("x")); err == nil {
		t.Fatal("a reader that is no socket")
	}
	f, err := os.CreateTemp(t.TempDir(), "f")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := OSPeerUnit(f); err == nil {
		t.Fatal("a file that is no socket")
	}
}
