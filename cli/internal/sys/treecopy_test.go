package sys

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCopyTreeKeepsTheTree(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	outside := filepath.Join(dir, "outside")
	need(t, os.MkdirAll(filepath.Join(src, "sub"), 0o750))
	need(t, os.WriteFile(outside, []byte("secret"), 0o600))
	need(t, os.WriteFile(filepath.Join(src, "sub", "f"), []byte("data"), 0o640))
	need(t, os.Chmod(filepath.Join(src, "sub", "f"), os.ModeSetuid|0o755))
	need(t, os.Symlink(outside, filepath.Join(src, "link")))
	need(t, os.Symlink("../outside", filepath.Join(src, "sub", "rel")))
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	need(t, os.Chtimes(filepath.Join(src, "sub", "f"), old, old))
	need(t, os.Chtimes(filepath.Join(src, "sub"), old, old))

	dst := filepath.Join(dir, "dst")
	need(t, CopyTree(src, dst))
	fi, err := os.Lstat(filepath.Join(dst, "sub", "f"))
	need(t, err)
	if fi.Mode()&(os.ModePerm|os.ModeSetuid) != os.ModeSetuid|0o755 || !fi.ModTime().Equal(old) {
		t.Errorf("file: mode %v time %v", fi.Mode(), fi.ModTime())
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "sub", "f")); string(b) != "data" {
		t.Errorf("file bytes %q", b)
	}
	di, _ := os.Lstat(filepath.Join(dst, "sub"))
	if di.Mode().Perm() != 0o750 || !di.ModTime().Equal(old) {
		t.Errorf("dir: mode %v time %v", di.Mode(), di.ModTime())
	}
	for _, l := range []string{"link", "sub/rel"} {
		li, err := os.Lstat(filepath.Join(dst, l))
		if err != nil || li.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: not copied as a link (%v)", l, err)
		}
	}
	if err := CopyTree(src, dst); err == nil {
		t.Error("an existing destination was copied into")
	}
	top := filepath.Join(dir, "top")
	need(t, os.Symlink(src, top))
	need(t, CopyTree(top, filepath.Join(dir, "top-copy")))
	if li, _ := os.Lstat(filepath.Join(dir, "top-copy")); li.Mode()&os.ModeSymlink == 0 {
		t.Error("a link at the top was followed")
	}
	fifoTree := filepath.Join(dir, "fifo-tree")
	need(t, os.Mkdir(fifoTree, 0o755))
	need(t, syscall.Mkfifo(filepath.Join(fifoTree, "pipe"), 0o644))
	if err := CopyTree(fifoTree, filepath.Join(dir, "fifo-copy")); err == nil {
		t.Error("a FIFO was copied")
	}
}

func TestSwapDirNeverFollowsALink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	need(t, os.Mkdir(victim, 0o755))
	need(t, os.WriteFile(filepath.Join(victim, "keep"), []byte("x"), 0o644))
	dest := filepath.Join(dir, "dest")
	need(t, os.Symlink(victim, dest))
	stage := filepath.Join(dir, "stage")
	need(t, os.Mkdir(stage, 0o755))
	moved, err := SwapDir(stage, dest, filepath.Join(dir, "old"))
	need(t, err)
	if !moved {
		t.Fatal("the old destination was not moved aside")
	}
	if fi, _ := os.Lstat(dest); !fi.IsDir() {
		t.Error("the stage is not in place")
	}
	if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
		t.Error("the link's target was touched")
	}
	need(t, os.Rename(dest, filepath.Join(dir, "dest2")))
	need(t, os.Mkdir(dest, 0o755))
	if _, err := SwapDir(filepath.Join(dir, "missing"), dest, filepath.Join(dir, "old2")); err == nil {
		t.Fatal("a missing stage swapped")
	}
	if fi, err := os.Lstat(dest); err != nil || !fi.IsDir() {
		t.Error("the destination was not put back")
	}
}

func need(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
