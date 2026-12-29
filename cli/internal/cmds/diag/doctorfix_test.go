package diag_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// --fix is quiet: a line per repair, then the report as ever; the repair's log is the details (printed under Details:
// when a repair failed, shown with -v), its warnings on standard error; the doctor's log keeps all of it.
func TestTheDoctorsRepairIsQuiet(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		h, root := doctorHarness(t) // an empty box: daemon-reload fails, so the units' repair does
		args := []string{"doctor", "--fix"}
		if verbose {
			args = append([]string{"-v"}, args...)
		}
		code := h.Run(registry(), args...)
		out, errOut := h.Out.String(), h.Err.String()
		lines := "✓ Fixed: ownership and modes\n✗ Could not fix: the units\n"
		if verbose { // the details come as they happen, before the line of the step that writes them
			lines = "   ownership manifest applied\n✓ Fixed: ownership and modes\n✗ Could not fix: the units\n   the repair finished. Checking again\n"
		}
		if code != 1 || !strings.HasPrefix(out, lines) ||
			!strings.Contains(errOut, "abox: warning: systemctl daemon-reload") {
			t.Fatalf("-v %v: exit %d: %q %q", verbose, code, out, errOut)
		}
		if verbose {
			if strings.Contains(errOut, "Details:") {
				t.Errorf("-v printed the details twice: %q", errOut)
			}
		} else if strings.Contains(out, "\n   ") || !strings.Contains(errOut, "Details:\n   ownership manifest applied\n") {
			t.Errorf("not quiet: %q %q", out, errOut)
		}
		log, err := os.ReadFile(filepath.Join(root, "var", "log", "abox", "doctor-"+clitest.Now.UTC().Format("20060102T150405Z")+".log"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"✓ Fixed: ownership and modes\n", "   ownership manifest applied\n", "abox: warning: systemctl daemon-reload",
			"✗ Could not fix: the units\n", "  [ok]   logs — "} {
			if !strings.Contains(string(log), want) {
				t.Errorf("-v %v: the log has no %q:\n%s", verbose, want, log)
			}
		}
	}
}

// Under --json standard output is the report alone: the repair's lines go to standard error.
func TestTheRepairUnderJSONLeavesTheReportAlone(t *testing.T) {
	h, _ := doctorHarness(t)
	code := h.Run(registry(), "doctor", "--fix", "--json")
	if out := h.Out.String(); code != 1 || !strings.HasPrefix(out, "{\n") || strings.Contains(out, "Fixed") ||
		!strings.Contains(h.Err.String(), "✓ Fixed: ownership and modes\n") {
		t.Fatalf("exit %d: %q %q", code, out, h.Err.String())
	}
}
