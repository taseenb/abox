package life

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// harnessUpgradeBox: an upgrade box whose harness is h, its unit (h's manifest's) in place of OpenCode's.
func harnessUpgradeBox(t *testing.T, h clitest.HarnessFixture, unit string, installExit int) (*upgradeBox, string, *[]Handover) {
	t.Helper()
	b := newUpgradeBox(t)
	src, handed := upgradeRun(t, b, installExit)
	var in map[string]any
	data, _ := os.ReadFile(b.p.Instance)
	if err := json.Unmarshal(data, &in); err != nil {
		t.Fatal(err)
	}
	in["extensions"].(map[string]any)[h.ID] = clitest.HarnessRecord(t, h)
	data, _ = json.Marshal(in)
	config := `{"schema_version":4}`
	if h != clitest.StubH {
		config = `{"schema_version":4,"extensions":{"` + h.ID + `":{}}}`
	}
	_ = os.Remove(filepath.Join(b.p.Systemd, "abox-opencode.service"))
	for path, text := range map[string]string{b.p.Instance: string(data) + "\n", filepath.Join(b.p.Etc, "config.json"): config + "\n",
		filepath.Join(b.p.Systemd, unit): "[Unit]\n"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b.units(unit)
	return b, src, handed
}

// An upgrade stops and starts the box's harness's unit, and its rollback stops it.
func TestUpgradeStopsAndStartsTheHarnessesOwnUnit(t *testing.T) {
	for _, c := range []struct {
		h    clitest.HarnessFixture
		unit string
	}{
		{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service"},
		{clitest.StubH, "abox-stubharness-agent.service"},
	} {
		b, src, handed := harnessUpgradeBox(t, c.h, c.unit, 0)
		if err := b.runUpgrade(src, false, handed); err != nil {
			t.Fatalf("%s: %v\n%s", c.h.ID, err, b.out.String())
		}
		calls := strings.Join(b.run.Calls(), "\n")
		for _, want := range []string{"systemctl stop abox-agentd.service " + c.unit + " abox-web.service", "systemctl start " + c.unit} {
			if !strings.Contains(calls, want) {
				t.Errorf("%s: no %q in\n%s", c.h.ID, want, calls)
			}
		}
		if strings.Contains(calls, "abox-opencode.service") {
			t.Errorf("%s: OpenCode's unit named:\n%s", c.h.ID, calls)
		}

		b, src, handed = harnessUpgradeBox(t, c.h, c.unit, 1)
		if err := b.runUpgrade(src, false, handed); err != ErrReported {
			t.Fatalf("%s: the failed upgrade: %v", c.h.ID, err)
		}
		calls = strings.Join(b.run.Calls(), "\n")
		if !strings.Contains(b.out.String(), "rolling back") || !strings.Contains(calls, "systemctl stop "+c.unit) ||
			strings.Contains(calls, "abox-opencode.service") {
			t.Errorf("%s: the rollback's calls:\n%s", c.h.ID, calls)
		}
	}
}

// With two harnesses installed, the upgrade stops both, then starts both, the default's first (agentd waits for its
// server), and the rollback stops both.
func TestUpgradeStopsAndStartsEveryHarness(t *testing.T) {
	for _, exit := range []int{0, 1} {
		b, src, handed := harnessUpgradeBox(t, clitest.ReleaseHarness("opencode"), "abox-opencode.service", exit)
		var in map[string]any
		data, _ := os.ReadFile(b.p.Instance)
		if err := json.Unmarshal(data, &in); err != nil {
			t.Fatal(err)
		}
		in["extensions"].(map[string]any)["claude-code"] = clitest.HarnessRecord(t, clitest.ReleaseHarness("claude-code"))
		data, _ = json.Marshal(in)
		for path, text := range map[string]string{b.p.Instance: string(data) + "\n",
			filepath.Join(b.p.Etc, "config.json"):                  `{"schema_version":4,"harness":"opencode","extensions":{"opencode":{},"claude-code":{}}}` + "\n",
			filepath.Join(b.p.Systemd, "abox-claude-code.service"): "[Unit]\n"} {
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		b.units("abox-claude-code.service")
		err := b.runUpgrade(src, false, handed)
		calls := strings.Join(b.run.Calls(), "\n")
		if exit == 1 {
			if err != ErrReported || !strings.Contains(calls, "systemctl stop abox-claude-code.service") {
				t.Errorf("the rollback: %v\n%s", err, calls)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, b.out.String())
		}
		if !strings.Contains(calls, "systemctl stop abox-agentd.service abox-opencode.service abox-claude-code.service abox-web.service") {
			t.Errorf("the stop:\n%s", calls)
		}
		opencode, claude, agentd := strings.Index(calls, "systemctl start abox-opencode.service"),
			strings.Index(calls, "systemctl start abox-claude-code.service"), strings.Index(calls, "systemctl start abox-agentd.service")
		if opencode < 0 || claude < opencode || agentd < claude {
			t.Errorf("the starts (%d %d %d):\n%s", opencode, claude, agentd, calls)
		}
	}
}
