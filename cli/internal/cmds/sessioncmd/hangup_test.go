package sessioncmd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/session"
	"github.com/taseenb/abox/cli/internal/sys"
)

// signalled is a runner whose TUI gets sig sent to this process while it runs, and ends when it is stopped.
type signalled struct {
	sys.Runner
	then func()
	sig  syscall.Signal
	seen []string
}

func (r *signalled) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	r.seen = append(r.seen, strings.Join(append([]string{c.Name}, c.Args...), " "))
	if r.then != nil {
		r.then()
	}
	if c.Name != "systemd-run" || r.sig == 0 {
		return sys.Result{}, nil
	}
	if err := syscall.Kill(syscall.Getpid(), r.sig); err != nil {
		return sys.Result{}, err
	}
	select {
	case <-ctx.Done():
		return sys.Result{}, ctx.Err()
	case <-time.After(10 * time.Second):
		return sys.Result{}, errors.New("still there")
	}
}

func TestASessionEndsWithItsTerminalAndNotWithItsCaller(t *testing.T) {
	c := session.Command{Name: "systemd-run", Args: []string{"--pty"}, Unit: "abox-dev-session-x.service"}
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		r := &signalled{sig: sig}
		if _, err := runOnTerminal(t.Context(), &cli.Env{Session: sys.Session{Runner: r}}, c); !errors.Is(err, context.Canceled) {
			t.Fatalf("%v: %v", sig, err)
		}
		if want := []string{"systemd-run --pty", "systemctl stop abox-dev-session-x.service"}; !slices.Equal(r.seen, want) {
			t.Fatalf("%v: %q", sig, r.seen)
		}
	}
	// abox's own stop (Ctrl-C reaches the TUI as a key of its terminal) does not end it, and nothing is stopped after it
	gone, cancel := context.WithCancel(t.Context())
	r := &signalled{then: cancel}
	if _, err := runOnTerminal(gone, &cli.Env{Session: sys.Session{Runner: r}}, c); err != nil || len(r.seen) != 1 {
		t.Fatalf("%v %q", err, r.seen)
	}
	// stopped, or its window closed, while abox prepared it: it never starts
	r = &signalled{}
	if _, err := runOnTerminal(gone, &cli.Env{Session: sys.Session{Runner: r}}, c); !errors.Is(err, context.Canceled) || len(r.seen) != 0 {
		t.Fatalf("%v %q", err, r.seen)
	}
}
