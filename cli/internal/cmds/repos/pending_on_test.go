//go:build aboxtesthooks

package repos_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/repoflow"
)

// repos add sets a new repository's values as one being added (repoflow.Values.Adding), not by dropping the values'
// warning by its words: with other words, the warning still does not show on the way to the apply that adds the
// repository.
func TestReposAddNeverShowsTheValuesWaitingWarning(t *testing.T) {
	t.Cleanup(repoflow.SetNotYetWords("%s is new to this box (other words). Run sudo abox repos add %s"))
	w := newWorld(t)
	w.catalog()
	file := filepath.Join(t.TempDir(), "app.env")
	w.write(file, []byte("APP_MODE=staging-box\n"), 0o600)
	w.terminal("")
	w.h.Prompt.Answers = []string{"y"}
	code, out, errOut := w.runAs("repos", "add", "o/r", "--env-file", file, "--plain", "APP_MODE")
	if code != 0 || !strings.Contains(out, "✓ Set 1 value") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if strings.Contains(out+errOut, "other words") {
		t.Errorf("the values' waiting warning, on the way to the apply that adds the repository: %q", out+errOut)
	}
}
