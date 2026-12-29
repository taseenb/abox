package diag_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/diag"
)

// A box not extended yet says what it lacks to start work, also while paused: a line per need with the command
// that adds each of the catalog's providers, and a needs list in the JSON.
func TestStatusSaysWhatABoxNeedsAlsoWhilePaused(t *testing.T) {
	w := newWorld(t)
	repo, err := filepath.Abs("../../../extensions")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, filepath.Join(w.root, "opt/abox/extensions")); err != nil {
		t.Fatal(err)
	}
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"docker":{}}}`, 0o644)
	w.write("etc/abox/STANDBY", "", 0o644)
	d := w.collect()
	data, err := json.Marshal(d.Needs)
	want := `[{"contract":"agent-harness@1","providers":["claude-code","opencode"]},{"contract":"repo-host@1","providers":["github"]}]`
	if err != nil || string(data) != want {
		t.Errorf("needs: %s %v, want %s", data, err, want)
	}
	got := diag.Render(d, nil).Text
	for _, line := range []string{
		"standby",
		"This box has no harness, so no work starts. Run sudo abox ext add claude-code or sudo abox ext add opencode to add one\n",
		"This box has no repo host, so no work starts. Run sudo abox ext add github to add one\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	// no harness, no model: nothing says to set one, which model set would refuse
	if d.Model != nil || strings.Contains(got, "model set") {
		t.Errorf("a model fact on a box with no harness: %+v\n%s", d.Model, got)
	}
	if !strings.Contains(got, "  Models      none, because no harness is installed\n") || strings.Contains(got, "not set") {
		t.Errorf("the models of a box with no harness:\n%s", got)
	}
	// a configured provider (added, config sync applies it) is no need
	w.write("etc/abox/config.json", `{"schema_version":4,"extensions":{"github":{},"opencode":{}}}`, 0o644)
	if d := w.collect(); d.Needs != nil {
		t.Errorf("needs with both configured: %+v", d.Needs)
	}
}
