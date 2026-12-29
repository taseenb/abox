package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// A changed input does not restart the server under another session's TUI: it keeps running, with a warning. With
// none attached it restarts, and a password made again restarts it whoever is attached (no new TUI could sign in).
func TestAChangedInputDoesNotRestartTheServerUnderAnotherSession(t *testing.T) {
	root := t.TempDir()
	s := spec(root)
	started := time.Now().Add(-time.Hour)
	for _, f := range inputs(s) {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	open := func(attached string) (string, []string) {
		r := &systest.FakeRunner{}
		r.On("systemctl", "show").Prints(state("active", started.Unix()))
		r.On("systemctl", "list-units").Prints(attached)
		r.On("systemctl", "stop").Exits(0)
		r.On("systemd-run").Exits(0)
		var warned []string
		d := deps(r, &clock{started}, listening)
		d.Warn = func(format string, a ...any) { warned = append(warned, fmt.Sprintf(format, a...)) }
		if _, err := EnsureServer(context.Background(), d, s); err != nil {
			t.Fatal(err)
		}
		return strings.Join(r.Calls(), "\n"), warned
	}
	other := box.DevUnitPrefix + "session-opencode-0a1b2c3d.service loaded active running abox-dev-session\n"
	// the password is made under an attached session: restarted all the same
	if calls, warned := open(other); !strings.Contains(calls, "systemctl stop "+box.DevServerUnit("opencode")) || len(warned) > 0 {
		t.Errorf("a new password did not restart the server:\n%s\n%q", calls, warned)
	}
	// every input is newer than the start (the files were just written): kept while another session is attached
	calls, warned := open(other)
	if strings.Contains(calls, "systemctl stop") || strings.Contains(calls, "systemd-run") {
		t.Errorf("the server was restarted under another session:\n%s", calls)
	}
	if len(warned) != 1 || warned[0] != KeptServerWarning("OpenCode") {
		t.Errorf("warned %q", warned)
	}
	if !strings.Contains(calls, "systemctl list-units --type=service --state=active --plain --no-legend abox-dev-session-opencode-*.service") {
		t.Errorf("the attached sessions were not asked:\n%s", calls)
	}
	// none attached: restarted
	if calls, warned := open(""); !strings.Contains(calls, "systemctl stop "+box.DevServerUnit("opencode")) || len(warned) > 0 {
		t.Errorf("a changed input did not restart the server with no session attached:\n%s\n%q", calls, warned)
	}
}
