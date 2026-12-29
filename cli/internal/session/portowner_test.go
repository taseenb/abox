package session

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// owners: the port's listeners are these uids.
func owners(uids ...uint32) func(netip.AddrPort) ([]uint32, error) {
	return func(a netip.AddrPort) ([]uint32, error) {
		if a.String() != box.DevHarnessAddr() {
			return nil, errors.New("asked about " + a.String())
		}
		return uids, nil
	}
}

// startServer: the server is inactive, so EnsureServer starts it, then reads the port's owners.
func startServer(t *testing.T, o func(netip.AddrPort) ([]uint32, error)) (string, error) {
	t.Helper()
	root := t.TempDir()
	s := spec(root)
	r := &systest.FakeRunner{}
	r.On("systemctl", "show").Prints(state("inactive", 0))
	r.On("systemd-run").Exits(0)
	d := deps(r, &clock{time.Unix(1000, 0)}, listening)
	d.Owners = o
	_, err := EnsureServer(context.Background(), d, s)
	password, rerr := os.ReadFile(box.DevPasswordFile(s.Paths, s.ID))
	if rerr != nil || len(password) == 0 {
		t.Fatalf("no password made: %v", rerr)
	}
	return string(password), err
}

func TestAPortAnotherAccountHoldsIsRefusedBeforeTheTUIGetsThePassword(t *testing.T) {
	for _, uids := range [][]uint32{{2000}, {1003, 2000}} {
		password, err := startServer(t, owners(uids...))
		if err == nil {
			t.Fatalf("%v: another account's listener was taken for the person's server", uids)
		}
		if !strings.Contains(err.Error(), "another account (uid 2000) holds 127.0.0.1:49384") {
			t.Errorf("%v: %v", uids, err)
		}
		if strings.Contains(err.Error(), strings.TrimSpace(password)) {
			t.Error("the password is in the error")
		}
	}
}

func TestThePersonsListenerPasses(t *testing.T) {
	if _, err := startServer(t, owners(1003)); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnknownOwnerIsRefused(t *testing.T) {
	_, err := startServer(t, func(netip.AddrPort) ([]uint32, error) { return nil, errors.New("no TCP table") })
	if err == nil || !strings.Contains(err.Error(), "could not tell who listens on 127.0.0.1:49384") {
		t.Errorf("%v", err)
	}
	if _, err := startServer(t, nil); err == nil {
		t.Error("no way to tell the owner, and the session opened")
	}
}

func TestNoListenerYetKeepsWaiting(t *testing.T) {
	calls := 0
	_, err := startServer(t, func(netip.AddrPort) ([]uint32, error) {
		if calls++; calls < 3 {
			return nil, nil
		}
		return []uint32{1003}, nil
	})
	if err != nil || calls != 3 {
		t.Errorf("%v after %d reads", err, calls)
	}
}
