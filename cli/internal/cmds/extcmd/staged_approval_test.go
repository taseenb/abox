package extcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
)

// A staged tree installs only under its own id with its approving source.json; --staged takes 64 hex digits.
func TestAStagedTreeIsRefusedUnderAnotherIDWithoutItsApprovalOrByAPath(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, out, _ := w.run(nil, "ext", "stage", "--json", "--from", fixture(t))
	var c extflow.Consent
	if err := json.Unmarshal([]byte(out), &c); err != nil || code != 0 {
		t.Fatalf("exit %d %v", code, err)
	}
	before := w.extensions()
	for _, bad := range []string{"../../outside-hello", strings.ToUpper(c.Staged), c.Staged[:63]} {
		if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", bad, "--yes"); code != 2 || !strings.Contains(errOut, "--staged takes the staged tree's 64 hex digits") {
			t.Errorf("--staged %s: exit %d: %q", bad, code, errOut)
		}
	}
	if code, _, errOut := w.run(nil, "ext", "add", "outside-other", "--staged", c.Staged, "--yes"); code != 1 ||
		!strings.Contains(errOut, "the staged tree "+c.Staged+" is the extension outside-hello, not outside-other") {
		t.Errorf("another id: exit %d: %q", code, errOut)
	}
	srcFile := filepath.Join(w.catalog(), ext.StagedDir, c.Staged, ext.SourceFile)
	data, err := os.ReadFile(srcFile)
	if err != nil {
		t.Fatal(err)
	}
	var src map[string]any
	if err := json.Unmarshal(data, &src); err != nil {
		t.Fatal(err)
	}
	src["digest"] = "sha256:" + strings.Repeat("e", 64)
	data, _ = json.Marshal(src)
	w.write(srcFile, string(data))
	if code, _, errOut := w.run(nil, "ext", "add", "outside-hello", "--staged", c.Staged, "--yes"); code != 1 ||
		!strings.Contains(errOut, "is not approved by its "+ext.SourceFile) {
		t.Errorf("another approval: exit %d: %q", code, errOut)
	}
	if w.extensions() != before || len(w.applies) != 0 {
		t.Errorf("config %s, applies %v", w.extensions(), w.applies)
	}
	if _, err := os.Stat(filepath.Join(w.catalog(), "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("in the catalog: %v", err)
	}
}
