package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An outside extension's namespace accounts: apply refuses one it did not make and records those its packages made.

func helloWithPackage() map[string][]byte {
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"data":`, `"packages": {"apt": ["hello-server"]}, "data":`, 1))
	return files
}

func (w *extWorld) accountFiles(passwd, group string) {
	w.t.Helper()
	for path, text := range map[string]string{"/etc/passwd": "root:x:0:0:root:/root:/bin/bash\n" + passwd, "/etc/group": "root:x:0:\n" + group} {
		if err := os.MkdirAll(filepath.Dir(w.root+path), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(w.root+path, []byte(text), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestAnAccountTheExtensionDidNotMakeIsRefused(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("hello:x:120:120::/nonexistent:/usr/sbin/nologin\n", "hello:x:120:\n")
	w.addOutside("hello", helloTree())
	err := w.e.Apply(w.desired(`{"extensions": {"hello": {}}}`))
	if err == nil || !strings.Contains(err.Error(), "hello is an account of this box (uid 120) that hello did not make") ||
		!strings.Contains(err.Error(), "hello is a group of this box (gid 120) that hello did not make") {
		t.Fatalf("apply: %v", err)
	}
	if _, ok := w.state()["hello"]; ok {
		t.Errorf("recorded: %+v", w.state()["hello"])
	}
}

func TestTheAccountsItsPackagesMadeAreItsOwn(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.pkgs.made = func() {
		w.accountFiles("hello:x:121:121::/nonexistent:/usr/sbin/nologin\n", "hello:x:121:\nhello-data:x:122:\n")
	}
	w.pkgs.aptRemoves = true
	w.run.On("userdel").Responds(func(c sys.Cmd) sys.Result {
		w.accountFiles("", "hello-data:x:122:\n") // userdel takes the account's own group with it
		return sys.Result{}
	})
	w.run.On("groupdel").Responds(func(c sys.Cmd) sys.Result {
		w.accountFiles("", "")
		return sys.Result{}
	})
	w.addOutside("hello", helloWithPackage())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if got := w.state()["hello"].Accounts(); !slices.Equal(got, []string{"hello", "hello-data"}) {
		t.Fatalf("the record's accounts: %q", got)
	}
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if got := w.state()["hello"].Accounts(); !slices.Equal(got, []string{"hello", "hello-data"}) {
		t.Errorf("the record's accounts again: %q", got)
	}

	w.mustApply(w.desired(`{"extensions": {}}`))
	var deleted []string
	for _, c := range w.run.Calls() {
		if strings.HasPrefix(c, "userdel ") || strings.HasPrefix(c, "groupdel ") {
			deleted = append(deleted, c)
		}
	}
	if !slices.Equal(deleted, []string{"userdel hello", "groupdel hello-data"}) {
		t.Errorf("deleted: %q", deleted)
	}
}

func TestAPackageAccountFromBeforeTheExtensionIsNotItsOwn(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.pkgs.have["hello-server"] = true
	w.accountFiles("hello:x:121:121::/nonexistent:/usr/sbin/nologin\n", "")
	w.addOutside("hello", helloWithPackage())
	if err := w.e.Apply(w.desired(`{"extensions": {"hello": {}}}`)); err == nil || !strings.Contains(err.Error(), "that hello did not make") {
		t.Fatalf("apply: %v", err)
	}
}

// Data folders are root's 0700, or 0750 to the id's group when its packages made them.
func TestAnOutsideExtensionsDataFoldersAreClosed(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	// left 0755: the next apply closes it
	if err := os.Chmod(w.root+"/var/lib/hello", 0o755); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if info, err := os.Stat(w.root + "/var/lib/hello"); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("its data folder: %v %v", info, err)
	}
	if info, err := os.Stat(w.root + "/var/lib"); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("/var/lib: %v %v", info, err)
	}
}

func TestADataFolderIsOpenToTheGroupItsPackagesMade(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.pkgs.made = func() {
		w.accountFiles("hello:x:121:121::/nonexistent:/usr/sbin/nologin\n", "hello:x:121:\n")
	}
	files := helloWithPackage()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"dirs": ["/var/lib/hello"`, `"dirs": ["/var/lib/hello/db", "/var/backups/hello"`, 1))
	w.addOutside("hello", files)
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	for _, dir := range []string{"/var/lib/hello", "/var/lib/hello/db", "/var/backups/hello"} {
		if info, err := os.Stat(w.root + dir); err != nil || info.Mode().Perm() != 0o750 {
			t.Errorf("%s: %v %v", dir, info, err)
		}
	}
}

type chownFS struct {
	sys.FS
	owners map[string][2]int
}

func (f chownFS) Lchown(path string, uid, gid int) error {
	f.owners[path] = [2]int{uid, gid}
	return nil
}

func (f chownFS) OwnDir(path string, mode os.FileMode, uid, gid int) error {
	f.owners[path] = [2]int{uid, gid}
	return f.FS.OwnDir(path, mode, -1, -1)
}

// WriteFileAs: the files' owners are not this test's
func (f chownFS) WriteFileAs(path string, data []byte, mode os.FileMode, _, _ int) error {
	return f.FS.WriteFileAs(path, data, mode, -1, -1)
}

// An owned data folder is UID:UID 0700 at every apply, the folder only; the levels above stay root's 0700 so a host
// account sharing the uid cannot reach it.
func TestAnOwnedDataFolderKeepsItsOwnerAtEveryApply(t *testing.T) {
	fs := chownFS{FS: sys.OSFS{NoSync: true}, owners: map[string][2]int{}}
	w := newExtWorldOn(t, fs)
	w.e.B.Owners = true
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"dirs": ["/var/lib/hello"`,
		`"owners": {"/var/backups/hello/db": 999}, "dirs": ["/var/lib/hello"`, 1))
	w.addOutside("hello", files)
	below := w.root + "/var/backups/hello/db/pgdata"
	for i := range 2 {
		w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
		if i == 0 {
			// what the container makes below its folder is its own: never chowned back
			if err := os.Mkdir(below, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for dir, want := range map[string][2]int{"/var/backups/hello/db": {999, 999}, "/var/backups/hello": {0, 0}} {
			if got, ok := fs.owners[w.root+dir]; !ok || got != want {
				t.Errorf("apply %d: %s owned by %v (%v), want %v", i+1, dir, got, ok, want)
			}
			if info, err := os.Stat(w.root + dir); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("apply %d: %s: %v %v", i+1, dir, info, err)
			}
		}
		if _, ok := fs.owners[below]; ok {
			t.Errorf("apply %d: chowned below the owned folder", i+1)
		}
		clear(fs.owners)
	}
	if e, ok := w.state()["hello"].Journal.Get(ext.KindDataDir, "/var/backups/hello/db"); !ok || e.Data.Owner != 999 {
		t.Errorf("its journal entry: %+v %v", e, ok)
	}
}
