package sys

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
)

func names(t *testing.T, dir string) []string {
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

func TestWriteFileIsAtomicAndSetsTheMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	var f OSFS
	if err := f.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteFile(path, []byte("two"), 0o640); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(got) != "two" || info.Mode().Perm() != 0o640 {
		t.Fatalf("%q %v", got, info.Mode())
	}
	if n := names(t, dir); len(n) != 1 {
		t.Fatalf("a temporary file was left behind: %v", n)
	}
}

func TestAtomicWritesSyncUnlessTheWorldIsThrownAway(t *testing.T) {
	synced := 0
	defer func(was func(*os.File) error) { syncFile = was }(syncFile)
	syncFile = func(f *os.File) error { synced++; return f.Sync() }
	for _, c := range []struct {
		fs   OSFS
		want int
	}{{OSFS{}, 3}, {OSFS{NoSync: true}, 0}} {
		synced = 0
		dir := t.TempDir()
		path := filepath.Join(dir, "f")
		if err := c.fs.WriteFile(path, []byte("one"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.fs.WriteFileAs(path, []byte("two"), 0o640, -1, -1); err != nil {
			t.Fatal(err)
		}
		if err := c.fs.WriteSecret(path, secret.New([]byte("three")), 0o600); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		info, _ := os.Stat(path)
		if string(got) != "three" || info.Mode().Perm() != 0o600 || synced != c.want {
			t.Errorf("NoSync %v: %q %v, %d syncs, want three -rw------- and %d", c.fs.NoSync, got, info.Mode().Perm(), synced, c.want)
		}
		if left := names(t, dir); !reflect.DeepEqual(left, []string{"f"}) {
			t.Errorf("NoSync %v left %v", c.fs.NoSync, left)
		}
	}
}

func TestWriteFileFailureLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	var f OSFS
	if err := f.WriteFile(filepath.Join(dir, "missing", "x"), []byte("x"), 0o644); err == nil {
		t.Fatal("a missing directory is an error")
	}
	if err := f.WriteFile(dir, []byte("x"), 0o644); err == nil { // the target is a directory: the rename fails
		t.Fatal("renaming over a directory is an error")
	}
	if n := names(t, dir); len(n) != 0 {
		t.Fatalf("leftovers: %v", n)
	}
}

func TestUnsafePathsAreRefused(t *testing.T) {
	var f OSFS
	for _, p := range []string{"", "/", "//"} {
		if f.WriteFile(p, nil, 0o644) == nil || f.EnsureDir(p, 0o755) == nil || f.RemoveAll(p) == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}

func TestEnsureDirCreatesParentsAndRepairsTheMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a", "b")
	var f OSFS
	if err := os.MkdirAll(path, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := f.EnsureDir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("an existing directory is repaired, got %v", info.Mode())
	}
	if err := f.EnsureDir(path, 0o700); err != nil {
		t.Fatalf("it is idempotent: %v", err)
	}
}

func TestWriteSecretIsNeverOpenToGroupOrOthers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	var f OSFS
	for _, mode := range []fs.FileMode{0o644, 0o640, 0o604, 0o660, 0o666} {
		if err := f.WriteSecret(path, secret.FromString("tok"), mode); err == nil {
			t.Errorf("mode %04o was accepted for a secret", mode)
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a refused secret must not leave a file")
	}
	if err := f.WriteSecret(path, secret.FromString("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(got) != "tok" || info.Mode().Perm() != 0o600 || len(names(t, dir)) != 1 {
		t.Fatalf("%q %v %v", got, info.Mode(), names(t, dir))
	}
}

func TestCreateFileWritesInPlaceWithTheModeAndNeverThroughALink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.js")
	if err := (OSFS{}).CreateFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (OSFS{}).CreateFile(path, []byte("2"), 0o640); err != nil { // there already: emptied and rewritten
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	got, _ := os.ReadFile(path)
	if err != nil || string(got) != "2" || info.Mode().Perm() != 0o640 || len(names(t, dir)) != 1 {
		t.Fatalf("%q %v %v %v", got, info, err, names(t, dir))
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.js")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := (OSFS{}).CreateFile(link, []byte("x"), 0o644); err == nil {
		t.Fatal("wrote through a link")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Fatalf("the link's target changed: %q", got)
	}
}

func TestAppendFileAddsAtTheEndAndNeverThroughALink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "admin.jsonl")
	created, err := (OSFS{}).AppendFile(path, []byte("one\n"), 0o640)
	if err != nil || !created {
		t.Fatalf("first append: created %v, %v", created, err)
	}
	if err := os.Chmod(path, 0o600); err != nil { // a mode set since is kept
		t.Fatal(err)
	}
	if created, err := (OSFS{}).AppendFile(path, []byte("two\n"), 0o644); err != nil || created {
		t.Fatalf("second append: created %v, %v", created, err)
	}
	info, err := os.Stat(path)
	got, _ := os.ReadFile(path)
	if err != nil || string(got) != "one\ntwo\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v %v", got, info, err)
	}
	if created, err := (OSFS{}).AppendFile(filepath.Join(dir, "new"), nil, 0o640); err != nil || !created {
		t.Fatalf("a new empty file: %v %v", created, err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "new")); info.Mode().Perm() != 0o640 {
		t.Fatalf("a new file's mode: %v", info.Mode())
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.jsonl")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := (OSFS{}).AppendFile(link, []byte("x"), 0o640); err == nil {
		t.Fatal("appended through a link")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Fatalf("the link's target changed: %q", got)
	}
}

func TestEnsureDirMakesParentsAsMkdirP(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	root := t.TempDir()
	dir := filepath.Join(root, "run", "abox")
	if err := (OSFS{}).EnsureDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{filepath.Join(root, "run"): 0o755, dir: 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %o", path, info.Mode().Perm(), err, want)
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (OSFS{}).EnsureDir(file, 0o755); err == nil {
		t.Error("a file was taken for a directory")
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Errorf("the file's mode changed: %o", info.Mode().Perm())
	}
}
