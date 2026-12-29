package ext

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// data.owners: a folder strictly below /var/lib/ID or /var/backups/ID, outside an own service's state folder, with
// nothing declared below it, owned by a uid neither root's nor nobody's.
func TestDataOwners(t *testing.T) {
	owners := func(o map[string]any, dirs ...any) func(m map[string]any) {
		return func(m map[string]any) {
			data := m["data"].(map[string]any)
			data["owners"] = o
			if dirs != nil {
				data["dirs"] = dirs
			}
		}
	}
	m, problems := loadEdited(t, owners(map[string]any{"/var/backups/ext-test/db": 999}))
	if problems != nil {
		t.Fatalf("a valid owner: %q", problems)
	}
	if got := m.DataDirs(); !slices.Equal(got, []string{"/var/lib/ext-test", "/var/backups/ext-test/db"}) {
		t.Errorf("its data folders: %q", got)
	}
	if uid, ok := m.DataOwner("/var/backups/ext-test/db"); !ok || uid != 999 {
		t.Errorf("its owner: %d %v", uid, ok)
	}
	for _, c := range []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"the root itself", owners(map[string]any{"/var/backups/ext-test": 999}), `data.owners: "/var/backups/ext-test" must be below /var/lib/ext-test or /var/backups/ext-test`},
		{"another's folder", owners(map[string]any{"/var/lib/other/db": 999}), `data.owners: "/var/lib/other/db" must be below`},
		{"the agents' home", owners(map[string]any{"~/.local/share/ext-test/db": 1000}), `data.owners: "~/.local/share/ext-test/db" is not a clean absolute path`},
		{"root's uid", owners(map[string]any{"/var/backups/ext-test/db": 0}), `data.owners: "/var/backups/ext-test/db": uid 0 must be 1-65533`},
		{"nobody's uid", owners(map[string]any{"/var/backups/ext-test/db": 65534}), `uid 65534 must be 1-65533`},
		{"the own services' state folder", owners(map[string]any{"/var/lib/ext-test/db": 999}),
			`data.owners: "/var/lib/ext-test/db" is in /var/lib/ext-test, the state folder of the extension's own services`},
		{"a data folder below", owners(map[string]any{"/var/backups/ext-test/db": 999}, "/var/backups/ext-test/db/x"),
			`data.owners: "/var/backups/ext-test/db/x" is below the owned "/var/backups/ext-test/db"`},
		{"a string", owners(map[string]any{"/var/backups/ext-test/db": "999"}), `data.owners./var/backups/ext-test/db: a whole number, not a string`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, problems := loadEdited(t, c.edit); !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Fatalf("want %q in:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
}

func loadEdited(t *testing.T, edit func(m map[string]any)) (*Manifest, []string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "ext-test")
	copyTree(t, "testdata/ext-test", dir)
	editManifest(t, dir, edit)
	c, problems := Load(osReader(), root, OriginOutside)
	return c["ext-test"], problems
}
