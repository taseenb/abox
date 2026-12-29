package life

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The state an uninstall keeps in /var/lib/abox is in retained.json, and --purge-data removes it.
func TestTheUninstallRetainsTheStoresAndTheSyncState(t *testing.T) {
	for _, purge := range []bool{false, true} {
		u, p, _ := runWorld(t, "")
		kept := stateKept(p)
		for _, f := range []string{filepath.Join(kept[0], "manifest.json"), kept[1]} {
			if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		editInstance(t, p, `"packages":[]`, jqPackage)
		u.Opt = UninstallOptions{Yes: true, PurgeData: purge}
		u.Test = true
		if err := u.Run(); err != nil {
			t.Fatalf("purge %v: %v", purge, err)
		}
		data, _ := os.ReadFile(p.Retained)
		for _, path := range kept {
			_, err := os.Stat(path)
			if purge {
				if !os.IsNotExist(err) || strings.Contains(string(data), path) {
					t.Errorf("--purge-data kept %s: %v", path, err)
				}
				continue
			}
			if err != nil || !strings.Contains(string(data), `"`+path+`"`) {
				t.Errorf("%s: %v; not in the retained record:\n%s", path, err, data)
			}
		}
	}
}
