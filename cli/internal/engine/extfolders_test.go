package engine

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// Every apply refuses an outside extension whose id folders (/run, /var/lib, /var/cache, /var/log, /var/backups) it
// did not make.

func (w *extWorld) mkdirs(dirs ...string) {
	w.t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(w.root+d, 0o755); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestAFolderAPackageMadeAfterTheInstallStopsTheApply(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if got := w.state()["hello"].Folders(); !slices.Equal(got, []string{"/var/lib/hello"}) {
		t.Fatalf("the record's folders: %q", got)
	}
	w.mkdirs("/var/cache/hello")
	err := w.e.Apply(w.desired(`{"extensions": {"hello": {}}}`))
	if err == nil || !strings.Contains(err.Error(), "/var/cache/hello is not a folder hello made") {
		t.Fatalf("apply: %v", err)
	}
	before := w.state()["hello"]
	err = w.e.Apply(w.desired(`{"extensions": {"hello": {"flag": "y"}}}`))
	if err == nil || !strings.Contains(err.Error(), "/var/cache/hello is not a folder hello made") {
		t.Fatalf("apply with a new option: %v", err)
	}
	if after := w.state()["hello"]; after.OptionsHash != before.OptionsHash || after.Status != before.Status {
		t.Errorf("the record changed: %+v", after)
	}
	if err := os.Remove(w.root + "/var/cache/hello"); err != nil {
		t.Fatal(err)
	}
	w.mustApply(w.desired(`{"extensions": {"hello": {"flag": "y"}}}`))
}

func TestTheFoldersItsUnitsAndPackagesMakeAreItsOwn(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.pkgs.made = func() { w.mkdirs("/var/log/hello") }
	w.addOutside("hello", helloWithPackage())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if got := w.state()["hello"].Folders(); !slices.Equal(got, []string{"/var/lib/hello", "/var/log/hello"}) {
		t.Fatalf("the record's folders: %q", got)
	}
	w.mkdirs("/run/hello") // its own services' RuntimeDirectory=
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	w.mustApply(w.desired(`{"extensions": {"hello": {"flag": "y"}}}`))
	if got := w.state()["hello"].Folders(); !slices.Equal(got, []string{"/var/lib/hello", "/var/log/hello", "/run/hello"}) {
		t.Errorf("the record's folders after a converge: %q", got)
	}
}

func TestARemovalDeletesTheRuntimeFolderItsUnitsMade(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.accountFiles("", "")
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	w.mkdirs("/run/hello") // its timer's first run, after the apply (RuntimeDirectory=, preserved)
	w.mustApply(w.desired(`{"extensions": {}}`))
	kept, err := ext.KeptOf(w.manifest())
	if got := kept["hello"].Folders(); err != nil || slices.Contains(got, "/run/hello") {
		t.Fatalf("the kept record's folders: %q %v", got, err)
	}
	if _, err := os.Stat(w.root + "/run/hello"); !os.IsNotExist(err) {
		t.Fatalf("/run/hello left: %v", err)
	}
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
}

// A release harness's /run/ID is emptied, not removed, while the box stays: the other harnesses' running units hide
// that folder, and its removal would lift their wall, so the folder the harness's next add makes would be theirs to
// read. Any other extension's goes, and an uninstall takes a harness's too.
func TestARemovedHarnesssRuntimeFolderIsEmptiedNotRemoved(t *testing.T) {
	w := newExtWorld(t)
	w.mkdirs("/run/claude-code/contracts", "/run/hello", "/run/private/hello")
	if err := os.WriteFile(w.root+"/run/claude-code/left", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := &undoBox{e: w.e}
	for _, p := range []string{"/run/claude-code", "/run/hello"} {
		if err := b.RemoveRunDir(p); err != nil {
			t.Fatal(err)
		}
	}
	if left, err := os.ReadDir(w.root + "/run/claude-code"); err != nil || len(left) > 0 {
		t.Errorf("the harness's /run folder: %v %v, want it there and empty", left, err)
	}
	for _, p := range []string{"/run/hello", "/run/private/hello"} {
		if _, err := os.Stat(w.root + p); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", p, err)
		}
	}
	if err := b.RemoveRunDir("/run/nothing"); err != nil {
		t.Errorf("a folder already gone: %v", err)
	}
	w.e.Uninstalling = true
	if err := b.RemoveRunDir("/run/claude-code"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.root + "/run/claude-code"); !os.IsNotExist(err) {
		t.Errorf("an uninstall left the harness's /run folder: %v", err)
	}
}
