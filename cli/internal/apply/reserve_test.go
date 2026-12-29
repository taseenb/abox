package apply

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A new unit, skill or sealed credential missing from box/reserve.go fails here, so no extension can take it.

func treeNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "..", dir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestTheUnitListsAreTheTrees(t *testing.T) {
	core := append([]string(nil), box.CoreUnits()...)
	sort.Strings(core)
	// systemd/ holds the units' templates and the core's tmpfiles.d file
	units := slices.DeleteFunc(treeNames(t, "systemd"), func(n string) bool { return n == "abox.tmpfiles" })
	if !reflect.DeepEqual(units, core) {
		t.Errorf("systemd/ has %v,\nbox.CoreUnits names %v", units, core)
	}
}

// abox ships no skill of its own.
func TestAboxShipsNoSkill(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "..", "config", "skills")); !os.IsNotExist(err) {
		t.Errorf("config/skills is back: %v", err)
	}
}

func TestEveryCredentialAboxSealsIsReserved(t *testing.T) {
	names := map[string]string{"SecretsCAKey": box.SecretsCAKey, "GatewaySecretCredential": box.GatewaySecretCredential}
	core := map[string]bool{}
	for _, c := range box.CoreCredentials() {
		core[c] = true
	}
	sealed := regexp.MustCompile(`\.Seal\(box\.([A-Za-z]+)`)
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range sealed.FindAllStringSubmatch(string(data), -1) {
			name, known := names[m[1]]
			if !known || !core[name] {
				t.Errorf("%s seals box.%s: add it to box.CoreCredentials (or say whose it is here)", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
