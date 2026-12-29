//go:build unix

package sys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyHome(t *testing.T) (*Home, string) {
	t.Helper()
	home := t.TempDir()
	ws := filepath.Join(home, "workspace")
	for _, d := range []string{"o__r/.git", "o__r/src"} {
		if err := os.MkdirAll(filepath.Join(ws, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "o__r/README"), []byte("hello\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "o__r/run.sh"), []byte("#!/bin/sh\n"), 0o750|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(ws, "o__r/run.sh"), 0o750|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README", filepath.Join(ws, "o__r/link")); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHome(home, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h, ws
}

func TestCopyOutCopiesTheTreeWithoutItsSpecialBits(t *testing.T) {
	h, ws := copyHome(t)
	dest := filepath.Join(privateDir(t), "kept")
	if _, err := h.CopyOut(ws, dest, -1, -1, -1); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "o__r/README")); string(data) != "hello\n" {
		t.Errorf("README %q", data)
	}
	if target, err := os.Readlink(filepath.Join(dest, "o__r/link")); err != nil || target != "README" {
		t.Errorf("the link: %q %v", target, err)
	}
	for p, want := range map[string]os.FileMode{dest: 0o700, filepath.Join(dest, "o__r"): 0o750, filepath.Join(dest, "o__r/README"): 0o640, filepath.Join(dest, "o__r/run.sh"): 0o750} {
		info, err := os.Lstat(p)
		if err != nil || info.Mode().Perm() != want || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			t.Errorf("%s: %v %v", p, info.Mode(), err)
		}
	}
}

func TestCopyOutFollowsNoLinkOutOfTheHome(t *testing.T) {
	h, ws := copyHome(t)
	secret := t.TempDir()
	if err := os.WriteFile(filepath.Join(secret, "shadow"), []byte("root:x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(ws, "o__r/evil")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(privateDir(t), "kept")
	if _, err := h.CopyOut(ws, dest, -1, -1, -1); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(dest, "o__r/evil")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link out was not copied as a link: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "o__r/evil/shadow")); err == nil {
		// a link to the outside: following it would read root's file; the copy itself must not hold it
		if data, _ := os.ReadFile(filepath.Join(dest, "o__r/evil/shadow")); string(data) == "root:x\n" {
			if info, _ := os.Lstat(filepath.Join(dest, "o__r/evil")); info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("a file outside the home was copied")
			}
		}
	}
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CopyOut(ws, filepath.Join(t.TempDir(), "k2"), -1, -1, -1); err == nil {
		t.Error("a workspace that is a link out of the home was copied")
	}
}

func TestCopyOutRefusesADestinationSomeoneElseControls(t *testing.T) {
	h, ws := copyHome(t)
	exists := t.TempDir()
	if _, err := h.CopyOut(ws, exists, -1, -1, -1); err == nil || !strings.Contains(err.Error(), "does not exist yet") {
		t.Errorf("an existing destination: %v", err)
	}
	linked := filepath.Join(t.TempDir(), "via")
	if err := os.Symlink(t.TempDir(), linked); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CopyOut(ws, filepath.Join(linked, "kept"), -1, -1, -1); err == nil || !strings.Contains(err.Error(), "A link is not accepted") {
		t.Errorf("a linked parent: %v", err)
	}
	open := t.TempDir()
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CopyOut(ws, filepath.Join(open, "kept"), -1, -1, -1); err == nil || !strings.Contains(err.Error(), "written by others") {
		t.Errorf("a parent others can write: %v", err)
	}
	if err := os.Chmod(open, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CopyOut(ws, filepath.Join(open, "kept"), -1, -1, -1); err != nil {
		t.Errorf("a sticky parent (/tmp) is fine: %v", err)
	}
	mine := t.TempDir()
	if _, err := h.CopyOut(ws, filepath.Join(mine, "kept"), os.Getuid(), -1, -1); err == nil || !strings.Contains(err.Error(), "belongs to the service account") {
		t.Errorf("a parent the service account owns: %v", err)
	}
}

// privateDir: a umask of 002 makes t.TempDir() 0775, which CopyOut rightly refuses as a destination's parent.
func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
