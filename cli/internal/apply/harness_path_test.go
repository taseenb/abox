package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// harnessPath's refusals, each with its reason: an unclean path, a backslash, a backup's name, a link on the way or at
// the end, a file on the way, a folder at the end.
func TestHarnessPathRefusesEachWayOutOrMisnamedOnItsOwn(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "folder"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644))
	must(os.Symlink(t.TempDir(), filepath.Join(dir, "linkdir")))
	must(os.Symlink(filepath.Join(dir, "file"), filepath.Join(dir, "linkfile")))
	b := &Box{S: sys.Session{FS: sys.OSFS{NoSync: true}}}
	for rel, why := range map[string]string{
		"./a": "is not a path inside", "a//b": "is not a path inside", "a/./b": "is not a path inside",
		"a/../b": "is not a path inside", "../a": "is not a path inside", "/a": "is not a path inside", "": "is not a path inside",
		`a\b`:            "is not a path inside",
		"f.bak.20261202": "the name of a backup",
		"folder/f.bak.1": "the name of a backup",
		"linkdir/x":      "goes through a symbolic link",
		"linkfile":       "goes through a symbolic link",
		"file/x":         "is not a folder",
		"folder":         "is not a file",
	} {
		got, err := b.harnessPath(dir, rel)
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %q, %v; want the refusal %q", rel, got, err, why)
		}
	}
	for _, rel := range []string{"new", "folder/new", "deep/er/new", "file", "folder.bak"} {
		if got, err := b.harnessPath(dir, rel); err != nil || got != filepath.Join(dir, rel) {
			t.Errorf("%q: %q, %v", rel, got, err)
		}
	}
}
