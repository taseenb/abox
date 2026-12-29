package main

import (
	"os"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

func testRegistry() *cli.Registry {
	return newRegistry(remote.NewClient(remote.NewResolver(sys.OSFS{NoSync: true}, func(string) string { return "" })))
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		h := clitest.New(nil)
		if code := h.Run(testRegistry(), arg); code != 0 {
			t.Fatalf("%s: exit %d, want 0", arg, code)
		}
		if want := "abox " + buildinfo.Version + "\n"; h.Out.String() != want {
			t.Fatalf("%s: got %q, want %q", arg, h.Out.String(), want)
		}
		if h.Err.Len() != 0 {
			t.Fatalf("%s: wrote to stderr: %q", arg, h.Err.String())
		}
	}
}

func TestUsageErrorsExitTwoAndSpeakOnStderr(t *testing.T) {
	for _, args := range [][]string{{"bogus"}, {"version", "extra"}, {"--nope"}, {"secret", "bogus"}} {
		h := clitest.New(nil)
		if code := h.Run(testRegistry(), args...); code != 2 || h.Out.Len() != 0 || h.Err.Len() == 0 {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, h.Out.String(), h.Err.String())
		}
	}
}

func TestABoxVerbHereExplainsWhereItRuns(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(testRegistry(), "status"); code != 1 || !strings.Contains(h.Err.String(), "runs on a box. Run abox -b BOX status") {
		t.Fatalf("exit %d, stderr %q", code, h.Err.String())
	}
}

func TestTheRegistryIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range testRegistry().Describe(true) {
		if seen[c.Command] {
			t.Fatalf("%s is registered twice", c.Command)
		}
		seen[c.Command] = true
		if !c.Hidden && strings.TrimSpace(c.Summary) == "" {
			t.Fatalf("%s has no summary", c.Command)
		}
	}
	for _, want := range []string{"version", "commands", "add", "list", "show", "remove", "default", "status", "doctor", "config edit", "provider login", "web", "web close", "web status", "web enable", "web disable"} {
		if !seen[want] {
			t.Fatalf("the binary lacks %s", want)
		}
	}
}

func TestEveryStopSignalCancelsTheContext(t *testing.T) {
	for _, sig := range stopSignals {
		ctx, stop := stopContext()
		if err := syscall.Kill(os.Getpid(), sig.(syscall.Signal)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
			t.Fatalf("%v did not cancel the context", sig)
		}
		stop()
	}
	var hup bool
	for _, sig := range stopSignals {
		hup = hup || sig == syscall.SIGHUP
	}
	if !hup {
		t.Fatal("SIGHUP must be a stop signal")
	}
}

// No retired schema, dev servers or plan references; a box command is read through a registered box.
func TestEveryHelpIsCurrent(t *testing.T) {
	stale := regexp.MustCompile(`Schema 2|schema 2\b|dev servers?|plans/|\(D[0-9]+\)|(?:^|[^.0-9])0\.[0-9]+\.[0-9]+(?:$|[^.0-9])`) // not an address
	allowed := regexp.MustCompile(`retired in 0\.[0-9]+\.[0-9]+`)
	for _, c := range testRegistry().All() {
		if c.Hidden {
			continue
		}
		h := clitest.New(nil)
		h.Env.KnownBox = func(name string) (bool, error) { return name == "fake", nil }
		args := append(strings.Fields(c.Name()), "--help")
		_ = h.Run(testRegistry(), args...)
		if strings.Contains(h.Err.String(), "needs a box") {
			h.Out.Reset()
			h.Err.Reset()
			_ = h.Run(testRegistry(), append([]string{"-b", "fake"}, args...)...)
		}
		text := allowed.ReplaceAllString(h.Out.String()+h.Err.String(), "")
		if !strings.Contains(text, c.Name()) || !strings.Contains(text, "\noptions:\n") {
			t.Fatalf("abox %s --help printed no help: %q", c.Name(), text)
		}
		if m := stale.FindAllString(text, -1); len(m) > 0 {
			t.Errorf("abox %s --help: %q", c.Name(), m)
		}
	}
}

func TestTheProcessWritesTheCLIsAuditLines(t *testing.T) {
	if env, _ := newEnv(); env.AuditWrite == nil {
		t.Fatal("newEnv sets no AuditWrite")
	}
}
