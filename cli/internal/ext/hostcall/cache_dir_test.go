package hostcall

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// foreignFS reports every Lstat'ed file as another uid's.
type foreignFS struct{ sys.OSFS }

type foreignInfo struct{ fs.FileInfo }

func (f foreignInfo) Sys() any { return &syscall.Stat_t{Uid: uint32(os.Geteuid()) + 1} }

func (foreignFS) Lstat(name string) (fs.FileInfo, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	return foreignInfo{info}, nil
}

// The shared cache is its own-named folder under the temp folder (a key with a slash is none), trusted only when the
// caller's; the sweep removes only the caller's old ones.
func TestTheSharedCacheKeyIsAWordAndItsFolderIsOurs(t *testing.T) {
	tmp := t.TempDir()
	getenv := func(k string) string { return map[string]string{"TMPDIR": tmp}[k] }
	h := &Host{FS: sys.OSFS{}, Getenv: getenv, CacheKey: "a/b"}
	if dir := h.cacheDir(); dir != "" {
		t.Errorf("a key with a slash: %q", dir)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("made under the temporary folder: %v", entries)
	}
	old := filepath.Join(tmp, "abox-hostcall.old")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	h = &Host{FS: foreignFS{}, Getenv: getenv, CacheKey: "55"}
	if dir := h.cacheDir(); dir != "" {
		t.Errorf("a folder of another owner was trusted: %q", dir)
	}
	if _, err := os.Lstat(old); err != nil {
		t.Errorf("the sweep removed a folder that is not ours: %v", err)
	}
	h = &Host{FS: sys.OSFS{}, Getenv: getenv, CacheKey: "56"}
	if h.cacheDir() == "" {
		t.Error("our own folder is no cache")
	}
	if _, err := os.Lstat(old); err == nil {
		t.Error("the sweep left an old folder of ours")
	}
}
