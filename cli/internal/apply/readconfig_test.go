package apply

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The configuration is read typed: missing, a directory or not JSON reads as empty; a document the validator refuses
// still reads its keys of the right type.
func TestReadConfigReadsTheFileTyped(t *testing.T) {
	dir := t.TempDir()
	files := sys.OSFS{NoSync: true}
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, path := range []string{filepath.Join(dir, "missing.json"), dir, write("bad.json", "{")} {
		if c := ReadConfig(files, path); c == nil || len(c.RepoSlugs()) != 0 || !c.BackupScheduled() {
			t.Errorf("%s: %+v", path, c)
		}
	}
	refused := write("refused.json", `{"repos": [{"slug": "o/a"}, {"slug": "o/b", "enabled": false}], "backup": {"scheduled": "no"},
		"extensions": {"github": {"auth": "token"}}}`)
	c := ReadConfig(files, refused)
	if got := c.EnabledRepoSlugs(); len(got) != 1 || got[0] != "o/a" || !c.BackupScheduled() {
		t.Errorf("a refused document: %v %v", got, c.BackupScheduled())
	}
}
