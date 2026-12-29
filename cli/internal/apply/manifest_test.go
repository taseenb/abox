package apply

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// A root path it cannot converge (a link) is reported and the apply goes on; a service-home directory it cannot
// prepare stops it.
func TestManifestApplyGoesOnPastARootPathAndStopsAtTheHome(t *testing.T) {
	root := t.TempDir()
	getenv := func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: getenv, Out: io.Discard, Err: io.Discard, Now: time.Now}
	b := New(context.Background(), s, p, false)
	if err := os.MkdirAll(filepath.Dir(p.LogDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), p.LogDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(p.Home, "workspace")); err != nil {
		t.Fatal(err)
	}
	var failed []string
	err = b.ManifestApply(false, "root", func(path string, _ error) { failed = append(failed, path) })
	if strings.Join(failed, " ") != p.LogDir {
		t.Errorf("reported %v, want only %s", failed, p.LogDir)
	}
	if info, statErr := os.Stat(p.StateDir); statErr != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the rows after the failed one were not applied: %v %v", info, statErr)
	}
	if err == nil || !strings.Contains(err.Error(), "could not prepare "+filepath.Join(p.Home, "workspace")) {
		t.Errorf("a home directory it cannot prepare: %v", err)
	}
}

// swapFS puts a link at dir right after it was looked at, as another account can in a folder of its own.
type swapFS struct {
	sys.OSFS
	dir, outside string
}

func (s swapFS) Lstat(path string) (fs.FileInfo, error) {
	info, err := s.OSFS.Lstat(path)
	if path == s.dir {
		_ = os.Remove(s.dir)
		_ = os.Symlink(s.outside, s.dir)
	}
	return info, err
}

func TestAnOwnedDirThatBecomesALinkIsRefused(t *testing.T) {
	root := t.TempDir()
	work, outside := filepath.Join(root, "work"), filepath.Join(root, "outside")
	for _, dir := range []string{work, outside} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b := &Box{}
	b.S.FS = swapFS{dir: work, outside: outside}
	if err := b.EnsureOwnedDirID(work, 0, 0, 0o700); err == nil {
		t.Error("the link was accepted")
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the link's target was changed: %v %v", info, err)
	}
}

func TestManifestInstallStopsAtTheFirstRowItCannotConverge(t *testing.T) {
	root := t.TempDir()
	getenv := func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := &systest.FakeRunner{}
	run.On("getent").Exits(2)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run, Getenv: getenv, Out: io.Discard, Err: io.Discard, Now: time.Now}
	b := New(context.Background(), s, p, false)
	if err := os.MkdirAll(filepath.Dir(p.LogDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), p.LogDir); err != nil {
		t.Fatal(err)
	}
	err = b.ManifestInstall(false)
	if err == nil || !strings.HasPrefix(err.Error(), "could not prepare "+p.LogDir+": refusing to manage a symbolic link") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(p.StateDir); !os.IsNotExist(err) {
		t.Errorf("a row after the failed one was made: %v", err)
	}
	if _, err := os.Stat(p.Etc); err != nil {
		t.Errorf("a row before it was not made: %v", err)
	}
	if err := os.Remove(p.LogDir); err != nil {
		t.Fatal(err)
	}
	if err := b.ManifestInstall(true); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{p.StateDir, p.Home + "/workspace", p.Etc + "/web/grants"} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
}
