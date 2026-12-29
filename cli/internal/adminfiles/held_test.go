package adminfiles_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
)

// A link swapped in between the check and the use is never followed out of the admin's home.
func TestHeldNeverFollowsALinkSwappedInAfterTheCheck(t *testing.T) {
	r := newEditRig(t, nil)
	outside := t.TempDir()
	secret := filepath.Join(outside, "shadow")
	if err := os.WriteFile(secret, []byte("root:x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.home, ".abox", "sub")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a.json")
	h, err := r.flow.Hold(context.Background(), "config", r.file, adminfiles.Holder{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	swapFile := func(string) { _ = os.Remove(file); _ = os.Symlink(secret, file) }
	swapDir := func(string) { _ = os.RemoveAll(dir); _ = os.Symlink(outside, dir) }
	reset := func() {
		_ = os.RemoveAll(dir)
		_ = os.MkdirAll(dir, 0o700)
		_ = os.WriteFile(file, []byte("{}"), 0o600)
	}

	for name, swap := range map[string]func(string){"file": swapFile, "dir": swapDir} {
		reset()
		restore := adminfiles.SetAfterCheck(swap)
		data, _, _ := h.Keep(file)
		restore()
		if string(data) == "root:x\n" {
			t.Errorf("Keep (%s swapped) read a file outside the home", name)
		}
	}

	reset()
	restore := adminfiles.SetAfterCheck(swapDir)
	_ = h.Remove(filepath.Join(dir, "shadow"))
	restore()
	if _, err := os.Stat(secret); err != nil {
		t.Errorf("Remove (dir swapped) deleted a file outside the home: %v", err)
	}

	reset()
	restore = adminfiles.SetAfterCheck(swapDir)
	_ = h.Write(filepath.Join(dir, "shadow"), []byte("pwned"), 0o600)
	restore()
	if data, _ := os.ReadFile(secret); string(data) != "root:x\n" {
		t.Errorf("Write (dir swapped) wrote outside the home: %q", data)
	}
}

// Root works in a folder that the admin's account can change at any moment.
func TestAFlowStaysInTheHomeWhenAFolderBecomesALink(t *testing.T) {
	for name, act := range map[string]func(r *editRig) error{
		"run": func(r *editRig) error { return r.flow.Run(context.Background(), r.target([]byte("new"))) },
		"remove": func(r *editRig) error {
			return r.flow.Remove(context.Background(), adminfiles.Removal{Paths: []string{r.file}, LockID: "config", What: "it"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newEditRig(t, nil)
			r.write("mine")
			outside := t.TempDir()
			kept := filepath.Join(outside, "config.json")
			if err := os.WriteFile(kept, []byte("theirs"), 0o600); err != nil {
				t.Fatal(err)
			}
			r.h.Prompt.Answers = []string{"y"}
			// the folder is swapped once the lock is held, at the first use of the file itself
			defer adminfiles.SetAfterCheck(func(path string) {
				if path == r.file {
					_ = os.Rename(filepath.Dir(r.file), filepath.Join(r.home, "moved"))
					_ = os.Symlink(outside, filepath.Dir(r.file))
				}
			})()
			if err := act(r); err == nil {
				t.Error("it went on through the link")
			}
			if data, _ := os.ReadFile(kept); string(data) != "theirs" || r.applied+r.sudoCalls() != 0 {
				t.Errorf("outside the home: %q, applied %d", data, r.applied+r.sudoCalls())
			}
		})
	}
	r := newEditRig(t, nil)
	r.write("mine")
	outside := t.TempDir()
	locks := filepath.Join(r.home, ".abox", ".locks")
	defer adminfiles.SetAfterCheck(func(path string) {
		if path == locks {
			_ = os.Symlink(outside, locks)
		}
	})()
	err := r.flow.Run(context.Background(), r.target(nil))
	if left, _ := os.ReadDir(outside); err == nil || len(left) > 0 {
		t.Errorf("the lock went through a link: %v, %d files outside", err, len(left))
	}
}
