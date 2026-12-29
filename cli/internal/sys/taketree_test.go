package sys

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTakeTreeClosesEveryEntryAndRefusesALink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o777); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for p, mode := range map[string]os.FileMode{dir: 0o777, sub: 0o777, file: 0o066} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := TakeTree(dir, -1, -1); err != nil {
		t.Fatal(err)
	}
	for p, mode := range map[string]os.FileMode{dir: 0o755, sub: 0o755, file: 0o644} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %v", p, info.Mode(), err, mode)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(sub, "link")); err != nil {
		t.Fatal(err)
	}
	if err := TakeTree(dir, -1, -1); err == nil {
		t.Error("a link was taken")
	}
}
