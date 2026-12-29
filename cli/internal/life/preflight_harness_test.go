package life

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The preflight plans the chosen harness's packages, none with --harness none.
func TestThePreflightPlansTheChosenHarnesssPackages(t *testing.T) {
	w := newPreflightWorld(t)
	w.pf.Harness = ""
	out, _ := w.check()
	if line(out, "OpenCode") != "" || line(out, "Claude") != "" {
		t.Errorf("--harness none planned a harness's packages:\n%s", out)
	}
	w = newPreflightWorld(t)
	w.pf.Harness = "claude-code"
	out, _ = w.check()
	if line(out, "OpenCode") != "" || !strings.HasPrefix(line(out, "Claude"), "  [plan] Claude — will install v") {
		t.Errorf("--harness claude-code: not its packages alone:\n%s", out)
	}
}

// A harness has one row, whatever its packages: Claude's two to install, the second one to install, and both in place.
func TestAHarnessHasOneRow(t *testing.T) {
	w := newPreflightWorld(t)
	w.pf.Harness = "claude-code"
	cat, _ := apply.Catalog(w.pf.S.FS, w.pf.Src, w.p)
	pins := cat["claude-code"].Packages.Npm
	if len(pins) < 2 {
		t.Fatalf("Claude has %d packages: this test needs a harness with several", len(pins))
	}
	first := pins[0]
	plan, there := "  [plan] Claude — will install v"+first.Version, "  [ok]   Claude — v"+first.Version+" in <ROOT>"+strings.TrimSuffix(first.Dir(), "/")
	for i, want := range []string{plan, plan, there} {
		out, _ := w.check()
		var rows []string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "] Claude — ") || strings.Contains(l, "]   Claude — ") {
				rows = append(rows, l)
			}
		}
		if len(rows) != 1 || rows[0] != want {
			t.Errorf("%d packages in place: rows %q, want %q", i, rows, want)
		}
		if i < len(pins) {
			w.write(filepath.Join(w.root, pins[i].Dir(), ext.NpmMarker), pins[i].Name+" "+pins[i].Version+" sha512-X\nx\n", 0o444)
		}
	}
}
