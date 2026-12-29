package extcmd

import (
	"strings"
	"testing"
)

// A failed apply says its step failed and prints the held log (the plan, what the verb changed) under "Details:".
func TestAFailedApplyPrintsTheDetails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.started = false
	code, out, errOut := w.run(nil, "ext", "add", "mise", "--yes")
	if code != 1 || !strings.Contains(out, "✗ The configuration was not applied\n") || strings.Contains(out, "adding mise") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "Details:\n") || !strings.Contains(errOut, "adding mise to <ROOT>/home/tester/.abox/config.json\n") ||
		!strings.Contains(errOut, "    + install mise ") {
		t.Errorf("the details: %q", errOut)
	}
}
