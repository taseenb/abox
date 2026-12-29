package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// An update's previous tree stays while that extension's record is failed and goes at its next settled apply
// (installed, or no record).
func TestAPreviousTreeGoesAtItsExtensionsSettledApply(t *testing.T) {
	w := newExtWorld(t)
	catalog := box.OutsideCatalog(w.p)
	if catalog == "" {
		t.Fatal("no outside catalog")
	}
	for _, id := range []string{"ext-dep", "ext-test", "gone"} {
		if err := os.MkdirAll(filepath.Join(ext.PrevTree(catalog, id), ext.OutsideTree), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ext.PrevTree(catalog, id)+".kept", []byte("2026-12-08T00:00:00Z\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.e.Apply(failingDep(w)); err == nil {
		t.Fatal("ext-dep did not fail")
	}
	entries, _ := os.ReadDir(filepath.Join(catalog, ext.StagedDir, ext.PrevDir))
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if len(left) != 2 || left[0] != "ext-dep" || left[1] != "ext-dep.kept" {
		t.Errorf("previous trees left: %q", left)
	}
}
