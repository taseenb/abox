package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// A sudo_remember in the registry that does not parse remembers nothing (never the default) and names the registry.
func TestAnInvalidSudoRememberInTheRegistryRemembersNothing(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config", "abox", "boxes.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema": 1, "boxes": [], "sudo_remember": "off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := env(map[string]string{"HOME": home})
	d, from, problem := RememberFor(getenv, NewResolver(sys.OSFS{NoSync: true}, getenv))
	if d != 0 || from != "sudo_remember is not valid" || problem == nil || !strings.Contains(problem.Error(), "sudo_remember in ") {
		t.Errorf("an invalid sudo_remember: %v, %q, %v", d, from, problem)
	}
}
