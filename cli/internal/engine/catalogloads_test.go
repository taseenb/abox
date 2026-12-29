//go:build aboxtesthooks

package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// age sets every entry below each of dirs to a time long past: a tree installed before this process started.
func age(t *testing.T, dirs ...string) {
	t.Helper()
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, old, old)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// One config sync loads the catalog once, however many steps read it; an extension added in the same process is seen by
// the next apply.
func TestOneCatalogLoadPerProcess(t *testing.T) {
	w, b, source := localityWorld(t)
	w.addOutside("outside-hello", outsideHello())
	age(t, w.catalog, box.OutsideCatalog(w.p))
	writeTestFile(t, source, localityConfig(`"docker": {}, "outside-hello": {}`), 0o600)
	before := apply.CatalogLoads()
	if err := b.Apply(source, false); err != nil {
		t.Fatalf("config sync: %v\n%s", err, w.text())
	}
	if n := apply.CatalogLoads() - before; n != 1 {
		t.Errorf("a config sync loaded the catalog %d times, want 1", n)
	}

	w.addOutside("outside-tools", outsideTools())
	writeTestFile(t, source, localityConfig(`"docker": {}, "outside-hello": {}, "outside-tools": {}`), 0o600)
	if err := b.Apply(source, false); err != nil {
		t.Fatalf("config sync: %v\n%s", err, w.text())
	}
	if inst, ok := w.state()["outside-tools"]; !ok || inst.Status != ext.StatusInstalled {
		t.Errorf("the extension added since: %+v", inst)
	}
}
