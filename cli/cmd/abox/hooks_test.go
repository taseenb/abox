//go:build aboxtesthooks

package main

import (
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

func TestTheTestBuildHasTheSuitesHooks(t *testing.T) {
	have := map[string]bool{}
	for _, c := range testRegistry().All() {
		have[strings.Join(c.Path, " ")] = true
	}
	for _, want := range []string{"internal paths", "internal sandbox", "internal install", "internal instance",
		"internal apply", "internal providers", "internal secrets", "internal models", "internal dev-account",
		"internal person-sandbox", "internal harness-sandbox", "internal helper-sandbox", "internal user-wall",
		"internal as-agents-walled", "internal ext-data"} {
		if !have[want] {
			t.Errorf("the test build has no %q", want)
		}
		delete(have, want)
	}
	for path := range have {
		if strings.HasPrefix(path, "internal ") {
			t.Errorf("the test build has %q, which no suite calls (cmds/testhooks: an exact list)", path)
		}
	}
}

// The person's sandbox hook prints session.Sandbox for the homes it is given (the privileged suite runs a unit in it):
// the person's home writable, the agents' and the admin's hidden; three homes or a usage error.
func TestThePersonSandboxHookPrintsTheSessionsSandbox(t *testing.T) {
	h := clitest.New(nil)
	if code := h.Run(testRegistry(), "internal", "person-sandbox", "/home/abox-dev", "/home/abox", "/home/admin"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	lines := strings.Split(strings.TrimSpace(h.Out.String()), "\n")
	for _, want := range []string{"ReadWritePaths=/home/abox-dev", "InaccessiblePaths=-/home/abox", "InaccessiblePaths=-/home/admin",
		"ProtectHome=read-only", "NoNewPrivileges=yes"} {
		found := false
		for _, l := range lines {
			found = found || l == want
		}
		if !found {
			t.Errorf("no %q in\n%s", want, h.Out.String())
		}
	}
	h = clitest.New(nil)
	if code := h.Run(testRegistry(), "internal", "person-sandbox", "/home/abox-dev"); code != 2 {
		t.Errorf("one home: exit %d, want 2 (usage)", code)
	}
}

// The harness sandbox hook prints a release harness's unit's wall as the core renders it (the privileged suite runs a
// stand-in in it): its own group, the agents' a supplementary one, the other harness's paths and folders under /run
// hidden; with make, the release's every harness's hidden folders are made in the home first.
func TestTheHarnessSandboxHookPrintsTheUnitsWall(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	extensions, _ := filepath.Abs("../../../extensions")
	h := clitest.New(nil)
	if code := h.Run(testRegistry(), "internal", "harness-sandbox", extensions, "opencode", me.Username); code != 0 {
		t.Fatalf("exit %d: %s", code, h.Err.String())
	}
	lines := strings.Split(strings.TrimSpace(h.Out.String()), "\n")
	for _, want := range []string{"User=" + me.Username, "Group=abox-harness-opencode", "ProtectProc=invisible",
		"InaccessiblePaths=-" + me.HomeDir + "/.claude", "InaccessiblePaths=-/run/claude-code",
		"TemporaryFileSystem=/run/credentials:ro", "BindReadOnlyPaths=-/run/credentials/abox-opencode.service",
		"RuntimeDirectory=opencode"} {
		if !slices.Contains(lines, want) {
			t.Errorf("no %q in\n%s", want, h.Out.String())
		}
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "InaccessiblePaths=-/run/credentials") {
			t.Errorf("a credentials' folder hidden by name, not by the wall: %q", l)
		}
		if strings.HasPrefix(l, "ExecStart") || strings.HasPrefix(l, "Environment") || strings.HasPrefix(l, "LoadCredential") {
			t.Errorf("a line that is no wall: %q", l)
		}
	}
	h = clitest.New(nil)
	if code := h.Run(testRegistry(), "internal", "harness-sandbox", extensions, "hindsight", me.Username); code == 0 {
		t.Error("an extension that is no harness printed a wall")
	}
	if code := clitest.New(nil).Run(testRegistry(), "internal", "harness-sandbox", extensions, "opencode", me.Username, "x"); code != 2 {
		t.Errorf("a fourth word but make: exit %d, want 2 (usage)", code)
	}
}
