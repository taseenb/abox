package extflow

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ext status says a previous tree is kept, its version and the way back.
func TestStatusSaysAPreviousTreeIsKept(t *testing.T) {
	var out bytes.Buffer
	(&Status{Extensions: []ExtStatus{{ID: "my-ext", Installed: true, Version: "2.0.0", Status: ext.StatusFailed,
		Previous: &Prev{Version: "1.0.0", KeptAt: "2026-12-08T10:00:00Z"}}}}).Human(&out, nil)
	want := "  previous tree kept: 1.0.0, from before the update of 2026-12-08. Run sudo abox ext update my-ext --back to go back to it\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("status:\n%s", out.String())
	}
}

// The staged trees' sweep leaves the previous trees alone.
func TestTheStagedSweepKeepsThePreviousTrees(t *testing.T) {
	catalog := t.TempDir()
	staged := filepath.Join(catalog, ext.StagedDir)
	old := filepath.Join(staged, strings.Repeat("ab", 32))
	for _, dir := range []string{old, ext.PrevTree(catalog, "my-ext")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	later := time.Now().Add(48 * time.Hour)
	pruneStaged(Env{S: sys.Session{FS: sys.OSFS{NoSync: true}, Now: func() time.Time { return later }}}, staged)
	if _, err := os.Stat(old); err == nil {
		t.Error("an old staged tree was not swept")
	}
	if _, err := os.Stat(ext.PrevTree(catalog, "my-ext")); err != nil {
		t.Errorf("the previous tree was swept: %v", err)
	}
}
