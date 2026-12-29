package apply

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's unit is its manifest's: the core's units, owed restart order and port wait follow it, for every harness.
func TestTheHarnessUnitIsTheActiveManifests(t *testing.T) {
	for _, c := range []struct {
		h    clitest.HarnessFixture
		unit string
		port bool
	}{
		{clitest.ReleaseHarness("opencode"), "abox-opencode.service", true},
		{clitest.ReleaseHarness("claude-code"), "abox-claude-code.service", false},
		{clitest.StubH, "abox-stubharness-agent.service", false},
	} {
		root := t.TempDir()
		clitest.ActiveHarness(t, root, c.h, c.unit)
		p, err := box.PathsFromEnv(func(k string) string { return map[string]string{"ABOX_ROOT": root}[k] }, nil)
		if err != nil {
			t.Fatal(err)
		}
		files := sys.OSFS{NoSync: true}
		if got := HarnessUnitAt(files, p); got != c.unit {
			t.Errorf("%s: the harness unit %q, want %q", c.h.ID, got, c.unit)
		}
		if got := HarnessServesPort(files, p); got != c.port {
			t.Errorf("%s: serves the port %v", c.h.ID, got)
		}
		b := &Units{Box: &Box{S: sys.Session{FS: files}, P: p}}
		if units := b.coreUnits(); units[0].Unit != c.unit || !units[0].RunsUse {
			t.Errorf("%s: the core's units %+v", c.h.ID, units)
		}
		// the owed file's order: the harness first said, last restarted; a file naming no unit is its restart
		owed := RestartOwed{Units: []OwedUnit{{Unit: "abox-agentd.service"}, {Unit: c.unit}, {Unit: "docker.service", As: "agents"}}, Harness: c.unit}
		if said, ordered := owed.Said(), owed.Ordered(); said[0].Unit != c.unit || ordered[2].Unit != c.unit {
			t.Errorf("%s: said %v, ordered %v", c.h.ID, said, ordered)
		}
	}
}
