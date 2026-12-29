package harnesscmd_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/diag"
)

// harness status: a block per installed harness, the default marked, a cheap problem and the full view of its harness
// as Next (here: no model); ID (or its alias) the block in full with the doctor's problems; --json the facts; a harness
// not installed is refused with its ext add, a word that is no harness is a usage error. Nothing asks the harness: no
// probe runs.
func TestHarnessStatusShowsEachHarness(t *testing.T) {
	h, reg := defaultWorld(t)
	code := h.Run(reg, "harness", "status")
	out := h.Out.String()
	if code != 0 || !strings.HasPrefix(out, "OpenCode (opencode) · for runs that name none\n  Version") ||
		!strings.Contains(out, "\n  Activity    no session open · no run now · $0.00 today\n") || strings.Contains(out, "Pins") ||
		!strings.HasSuffix(out, "\n\n! OpenCode: no model, so it runs nothing. Run sudo abox model set --harness opencode default <provider/model>\n"+
			"Next: sudo abox harness status opencode\n") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.Err.String())
	}
	for _, c := range h.Runner.Calls() {
		if strings.Contains(c, "doctor.ts") || strings.Contains(c, "curl") {
			t.Errorf("the harness was asked: %s", c)
		}
	}

	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "status", "opencode"); code != 0 || !strings.Contains(h.Out.String(), "\n  Pins ") ||
		!strings.Contains(h.Out.String(), "\n  Server ") || strings.Contains(h.Out.String(), "Next:") {
		t.Fatalf("one in full: exit %d:\n%s%s", code, h.Out.String(), h.Err.String())
	}

	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "status", "-v"); code != 0 || !strings.Contains(h.Out.String(), "\n  Pins ") {
		t.Fatalf("-v: exit %d:\n%s%s", code, h.Out.String(), h.Err.String())
	}

	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "status", "--json"); code != 0 {
		t.Fatalf("--json: exit %d: %s", code, h.Err.String())
	}
	var st diag.HarnessStatus
	if err := json.Unmarshal(h.Out.Bytes(), &st); err != nil || st.Default != "opencode" || len(st.Harnesses) != 1 || st.Checked {
		t.Fatalf("--json: %v %s", err, h.Out.String())
	}

	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "status", "claude"); code != 1 ||
		!strings.Contains(h.Err.String(), "claude-code is not installed. Run sudo abox ext add claude-code") {
		t.Fatalf("not installed: exit %d: %q %q", code, h.Out.String(), h.Err.String())
	}
	h, reg = defaultWorld(t)
	if code := h.Run(reg, "harness", "status", "nope"); code != 2 || !strings.Contains(h.Err.String(), "nope is not a harness. The harnesses: ") {
		t.Fatalf("nope: exit %d: %q", code, h.Err.String())
	}
}
