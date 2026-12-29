package diag_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// status shows the box's harness's unit, its manifest's, not abox-opencode.service always.
func TestStatusShowsTheHarnessesOwnUnit(t *testing.T) {
	for _, c := range []struct {
		h    clitest.HarnessFixture
		unit string
	}{
		{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service"},
		{clitest.StubH, "abox-stubharness-agent.service"},
	} {
		w := newWorld(t)
		var in map[string]any
		data, _ := os.ReadFile(filepath.Join(w.root, "etc", "abox", "instance.json"))
		if err := json.Unmarshal(data, &in); err != nil {
			t.Fatal(err)
		}
		in["extensions"].(map[string]any)[c.h.ID] = clitest.HarnessRecord(t, c.h)
		data, _ = json.Marshal(in)
		w.write("etc/abox/instance.json", string(data), 0o644)
		if c.h == clitest.ReleaseHarness("claude-code") {
			w.write("etc/abox/config.json", strings.Replace(configJSON, `"opencode": {`, `"claude-code": {`, 1), 0o644)
		}
		_ = os.Remove(filepath.Join(w.root, "etc", "systemd", "system", "abox-opencode.service"))
		w.write("etc/systemd/system/"+c.unit, "[Unit]\n", 0o644)
		var names []string
		for _, u := range w.collect().Units {
			names = append(names, u.Name)
		}
		if !slices.Equal(names, []string{c.unit, "abox-agentd.service", "abox-web.service"}) {
			t.Errorf("%s: the units %v", c.h.ID, names)
		}
	}
}
