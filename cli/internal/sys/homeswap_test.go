package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// SwapIn puts the staged folder in dest's place and removes the old one (an exchange on Linux, two renames elsewhere);
// with no dest it is one rename.
func TestSwapInReplacesAFolder(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHome(dir, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dest, stage, old := filepath.Join(dir, "a", "srv"), filepath.Join(dir, "a", ".srv.new-1"), filepath.Join(dir, "a", ".srv.old-1")
	write(filepath.Join(stage, "s.js"), "v1")
	if err := h.SwapIn(stage, dest, old); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dest, "gone.js"), "x")
	write(filepath.Join(stage, "s.js"), "v2")
	if err := h.SwapIn(stage, dest, old); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "s.js")); err != nil || string(got) != "v2" {
		t.Errorf("dest holds %q %v", got, err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "a"))
	if _, err := os.Lstat(filepath.Join(dest, "gone.js")); !os.IsNotExist(err) || len(entries) != 1 {
		t.Errorf("the old folder is left: %v %v", err, entries)
	}
}
