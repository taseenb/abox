package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// MakeMissingDir makes only the missing folders, the account's with the mode; it changes no folder that is there,
// never goes through a link or makes a folder at a file's path.
func TestMakeMissingDirMakesOnlyWhatIsMissing(t *testing.T) {
	base := t.TempDir()
	home, victim := filepath.Join(base, "home"), filepath.Join(base, "victim")
	for _, d := range []string{home + "/.local/share", victim} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, filepath.Join(home, ".link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHome(home, os.Getuid(), -1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, p := range []string{".local/share/x/y", ".link/z", ".file/z"} {
		if err := h.MakeMissingDir(filepath.Join(home, p), 0o700); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	for p, mode := range map[string]os.FileMode{".local/share": 0o755, ".local/share/x": 0o700, ".local/share/x/y": 0o700} {
		if info, err := os.Lstat(filepath.Join(home, p)); err != nil || !info.IsDir() || info.Mode().Perm() != mode {
			t.Errorf("%s: %v, want a %04o folder (%v)", p, info.Mode(), mode, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(victim, "z")); err == nil {
		t.Error("a folder was made through a link")
	}
	if info, err := os.Lstat(filepath.Join(home, ".file")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the file was changed: %v", err)
	}
	if err := h.MakeMissingDir(filepath.Join(base, "out"), 0o700); err == nil {
		t.Error("a path out of the home was made")
	}
}
