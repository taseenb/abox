package life

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// openAbove is the real file system but for the folders above top, which it says every account may enter: the test's
// temp folder may sit in a private one (macOS's TMPDIR is 0700).
type openAbove struct {
	sys.OSFS
	top string
}

type openDir string

func (d openDir) Name() string       { return filepath.Base(string(d)) }
func (d openDir) Size() int64        { return 0 }
func (d openDir) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (d openDir) ModTime() time.Time { return time.Time{} }
func (d openDir) IsDir() bool        { return true }
func (d openDir) Sys() any           { return nil }

func (o openAbove) Stat(path string) (fs.FileInfo, error) {
	if path != o.top && strings.HasPrefix(o.top, strings.TrimSuffix(path, "/")+"/") {
		return openDir(path), nil
	}
	return o.OSFS.Stat(path)
}

// The extensions' code is read by sandboxed accounts of their own (DynamicUser, ProtectHome=yes), which cannot reach a
// tree in the admin's home. The tree is refused first, before any change, naming what blocks it.
func TestASourceTheSandboxCannotReadIsRefused(t *testing.T) {
	for _, hidden := range []string{"/home/admin/abox-1.2.3", "/root/abox", "/run/user/1000/abox"} {
		if err := SandboxReadable(sys.OSFS{}, hidden, hidden, nil); err == nil || !strings.Contains(err.Error(), "hides") {
			t.Errorf("%s: %v, want a refusal saying the sandbox hides it", hidden, err)
		}
	}
	// a home the call hides by name (hostcall.SandboxHomes) outside
	// those folders is refused too, by its path; a folder beside it is not
	homes := []string{"/srv/abox", "/srv/admin"}
	for _, hidden := range []string{"/srv/admin/abox-1.2.3", "/srv/admin"} {
		if err := SandboxReadable(sys.OSFS{}, hidden, hidden, homes); err == nil ||
			!strings.Contains(err.Error(), "it is in /srv/admin, a home the extensions' sandbox hides from their code") {
			t.Errorf("%s: %v, want a refusal naming the home", hidden, err)
		}
	}
	if err := SandboxReadable(sys.OSFS{}, "/srv/admin-x/abox", "/srv/admin-x/abox", homes); err != nil {
		t.Errorf("a tree beside a home: %v", err)
	}
	// a home that is a link to where the tree lies is refused too, compared as it resolves
	linked := t.TempDir()
	real := filepath.Join(linked, "data", "admin")
	if err := os.MkdirAll(filepath.Join(real, "abox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(linked, "home-admin")); err != nil {
		t.Fatal(err)
	}
	tree, err := sys.OSFS{}.Resolve(filepath.Join(real, "abox"))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(linked, "home-admin")
	open := openAbove{top: filepath.Dir(filepath.Dir(tree))}
	if err := SandboxReadable(open, tree, tree, []string{home}); err == nil ||
		!strings.Contains(err.Error(), "it is in "+home+", a home the extensions' sandbox hides from their code") {
		t.Errorf("a tree under a home that is a link: %v, want a refusal naming the home", err)
	}
	if err := SandboxReadable(open, tree, tree, []string{filepath.Join(linked, "no-such-home")}); err != nil {
		t.Errorf("a home that does not resolve is kept as given: %v", err)
	}

	top := t.TempDir()
	files := openAbove{top: top}
	src := releaseTree(t, filepath.Join(top, "rel"), "1.2.3", 1)
	export := filepath.Join(src, "extensions", "claude-code", "exports.sh")
	if err := os.MkdirAll(filepath.Dir(export), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(export, []byte("#!/bin/bash\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// a checkout's private file outside extensions/ is root's alone: the sandbox never reads it
	if err := os.WriteFile(filepath.Join(src, ".llm.local"), []byte("key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SandboxReadable(files, src, src, nil); err != nil {
		t.Fatalf("a tree every account can read: %v", err)
	}
	for _, c := range []struct {
		name, path string
		mode       os.FileMode
		want       string
	}{
		{"a folder above it closed to others", top, 0o750, top + " does not let other accounts in"},
		{"the tree closed to others", src, 0o750, src + " cannot be read by other accounts"},
		{"an extension's folder closed to others", filepath.Dir(export), 0o750, filepath.Dir(export) + " cannot be read by other accounts"},
		{"an extension's file closed to others", export, 0o640, export + " cannot be read by other accounts"},
	} {
		t.Run(c.name, func(t *testing.T) {
			info, err := os.Stat(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(c.path, c.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(c.path, info.Mode().Perm()) })
			err = SandboxReadable(files, src, src, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "/tmp or /opt") {
				t.Errorf("%v, want %q and where to unpack it", err, c.want)
			}
		})
	}
}
