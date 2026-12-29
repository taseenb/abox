package sys_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestSystemdVersion(t *testing.T) {
	for _, c := range []struct {
		out  string
		want int
	}{
		{"systemd 259 (259.9-0ubuntu0.1)\n+PAM +AUDIT\n", 259},
		{"systemd 255 (255.4-1ubuntu8)\n", 255},
		{"systemd 252\n", 252},
	} {
		f := &systest.FakeRunner{}
		f.On("systemctl", "--version").Prints(c.out)
		if got, err := sys.SystemdVersion(context.Background(), f); err != nil || got != c.want {
			t.Errorf("%q: %d, %v; want %d", c.out, got, err, c.want)
		}
	}
}

// An answer that is not systemd's is an error, asked once: no sandbox is built on a guessed version.
func TestSystemdVersionRefusesAnAnswerNotSystemds(t *testing.T) {
	for _, out := range []string{"", "systemd x\n", "elogind 252\n"} {
		f := &systest.FakeRunner{}
		f.On("systemctl", "--version").Prints(out)
		got, err := sys.SystemdVersion(context.Background(), f)
		if err == nil || got != 0 || !strings.Contains(err.Error(), "systemctl --version") {
			t.Errorf("%q: %d, %v; want an error naming systemctl --version", out, got, err)
		}
		if n := len(f.Calls()); n != 1 {
			t.Errorf("%q: asked %d times, want once", out, n)
		}
	}
}

// A failed systemctl is asked once more: a second answer is read.
func TestSystemdVersionAsksAgainAfterAFailure(t *testing.T) {
	for name, fail := range map[string]func(*systest.FakeRule){
		"exit":  func(r *systest.FakeRule) { r.Exits(1) },
		"error": func(r *systest.FakeRule) { r.Fails(errors.New("timed out")) },
	} {
		f := &systest.FakeRunner{}
		fail(f.On("systemctl", "--version").Once())
		f.On("systemctl", "--version").Prints("systemd 257 (257.4-1)\n")
		if got, err := sys.SystemdVersion(context.Background(), f); err != nil || got != 257 {
			t.Errorf("%s then an answer: %d, %v; want 257", name, got, err)
		}
		if n := len(f.Calls()); n != 2 {
			t.Errorf("%s: asked %d times, want twice", name, n)
		}
	}
}

func TestSystemdVersionFailsClosedAfterTwoFailures(t *testing.T) {
	f := &systest.FakeRunner{}
	f.On("systemctl", "--version").Complains("Failed to connect to bus\n").Exits(1)
	got, err := sys.SystemdVersion(context.Background(), f)
	if err == nil || got != 0 {
		t.Fatalf("two failures: %d, %v; want an error", got, err)
	}
	for _, want := range []string{"systemctl --version", "exited with code 1", "Failed to connect to bus"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not say %q", err, want)
		}
	}
	if n := len(f.Calls()); n != 2 {
		t.Errorf("asked %d times, want twice", n)
	}
	if _, err := sys.SystemdVersion(context.Background(), nil); err == nil {
		t.Error("no runner: no error")
	}
}

// A cancelled run stops waiting for the second ask.
func TestSystemdVersionStopsWithItsContext(t *testing.T) {
	f := &systest.FakeRunner{}
	f.On("systemctl", "--version").Exits(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sys.SystemdVersion(ctx, f); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, want context.Canceled", err)
	}
	if n := len(f.Calls()); n != 1 {
		t.Errorf("asked %d times after the cancel, want once", n)
	}
}
