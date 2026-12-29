package systest

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestReadOnlyRefusesEveryChangeAndAllowsReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x")
	if err := os.WriteFile(path, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	ro := ReadOnly(sys.OSFS{})
	checks := map[string]error{
		"WriteFile":   ro.WriteFile(path, []byte("changed"), 0o644),
		"WriteSecret": ro.WriteSecret(path, secret.FromString("s"), 0o600),
		"EnsureDir":   ro.EnsureDir(filepath.Join(dir, "d"), 0o755),
		"OwnDir":      ro.OwnDir(filepath.Join(dir, "d"), 0o755, -1, -1),
		"Remove":      ro.Remove(path),
		"RemoveAll":   ro.RemoveAll(dir),
		"Rename":      ro.Rename(path, path+".2"),
		"Chmod":       ro.Chmod(path, 0o600),
		"CreateFile":  ro.CreateFile(path, []byte("changed"), 0o644),
		"Symlink":     ro.Symlink(path, path+".link"),
		"WriteFileAs": ro.WriteFileAs(path, []byte("changed"), 0o644, -1, -1),
		"Lchown":      ro.Lchown(path, -1, -1),
		"Link":        ro.Link(path, path+".2"),
	}
	_, checks["MkdirTemp"] = ro.MkdirTemp(dir, "t*")
	_, checks["CreateTemp"] = ro.CreateTemp(dir, "t*")
	_, checks["CreateWriter"] = ro.CreateWriter(path+".w", 0o600)
	_, checks["AppendFile"] = ro.AppendFile(path, []byte("changed"), 0o640)
	// a method added to FS later must be added here, and to readOnly, or this fails
	reads := map[string]bool{"ReadFile": true, "ReadFileLimit": true, "Open": true, "Stat": true, "Lstat": true, "ReadDir": true,
		"Readlink": true, "ReadTree": true, "Walk": true, "Resolve": true}
	fsType := reflect.TypeOf((*sys.FS)(nil)).Elem()
	for i := 0; i < fsType.NumMethod(); i++ {
		name := fsType.Method(i).Name
		if _, refused := checks[name]; !refused && !reads[name] {
			t.Errorf("FS.%s is neither a read nor checked as refused by ReadOnly", name)
		}
	}
	for name, err := range checks {
		if !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := ro.ReadFile(path)
	if err != nil || string(got) != "keep" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := ro.Stat(path); err != nil {
		t.Fatal(err)
	}
	if n := entryNames(t, dir); len(n) != 1 {
		t.Fatalf("a dry run changed the directory: %v", n)
	}
}
