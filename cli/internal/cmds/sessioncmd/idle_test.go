package sessioncmd

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/session"
)

// The idle timer's verb: --harness ID alone; it stops the person's server an hour after its last session and says so in
// the journal.
func TestTheIdleVerbStopsTheServerAnHourAfterTheLastSession(t *testing.T) {
	root := t.TempDir()
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"})
	p, err := box.PathsFromEnv(h.Env.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(box.DevPasswordDir(p, "opencode"), 0o700); err != nil {
		t.Fatal(err)
	}
	last := strconv.FormatInt(clitest.Now.Add(-2*time.Hour).Unix(), 10)
	if err := os.WriteFile(session.AttachedMark(p, "opencode"), []byte(last+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Runner.On("systemctl", "show").Prints("ActiveState=active\nActiveEnterTimestamp=@1\n")
	h.Runner.On("systemctl", "list-units").Prints("")
	h.Runner.On("systemctl", "stop").Exits(0)
	if code := h.Run(registry(), "session", "idle", "--harness", "opencode"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	if got, want := h.Out.String(), "abox-dev-opencode.service stopped: no session open for 120 minutes\n"; got != want {
		t.Errorf("said %q, want %q", got, want)
	}
	if calls := strings.Join(h.Runner.Calls(), "\n"); !strings.Contains(calls, "systemctl stop abox-dev-opencode.service abox-dev-opencode-idle.timer") {
		t.Errorf("the server and its timer were not stopped:\n%s", calls)
	}
}

func TestTheIdleVerbTakesAHarnessIDAlone(t *testing.T) {
	if id, err := IdleHarness("claude-code", nil); err != nil || id != "claude-code" {
		t.Fatalf("%q %v", id, err)
	}
	for _, c := range []struct{ harness, args string }{{"", ""}, {"../etc", ""}, {"opencode", "extra"}, {"", "opencode"},
		{"Open Code", ""}} {
		if _, err := IdleHarness(c.harness, strings.Fields(c.args)); !isUsage(err) {
			t.Errorf("%+v: %v, want a usage error", c, err)
		}
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir(), "ABOX_TEST": "1"})
	if code := h.Run(registry(), "session", "idle", "--harness", "../x"); code == 0 || !strings.Contains(h.Err.String(), "is no harness id") {
		t.Errorf("exit %d: %s", code, h.Err.String())
	}
}
