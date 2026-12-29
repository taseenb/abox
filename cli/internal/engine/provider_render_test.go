package engine

import (
	"os"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// The engine renders an agents' provider with the agents' account, the admin's home it hides and the box's limits
// (RenderInput.Agents), so its system unit renders at all.
func TestTheEngineRendersAnAgentsProvider(t *testing.T) {
	w := newExtWorld(t)
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "opencode")
	if err != nil {
		t.Fatal(err)
	}
	m.Dir = "/opt/abox/extensions/opencode"
	in, err := w.e.renderInput(m, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	units, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	unit := units["abox-opencode.service"]
	for _, line := range []string{"User=abox-agent", "InaccessiblePaths=-" + w.p.Home, "MemoryMax=8G", "WorkingDirectory=" + w.home + "/workspace"} {
		if !strings.Contains(unit, "\n"+line+"\n") {
			t.Errorf("no %q in\n%s", line, unit)
		}
	}
}
