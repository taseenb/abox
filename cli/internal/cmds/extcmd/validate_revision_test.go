//go:build aboxtesthooks

package extcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// ext validate passes a provider built for an older contract revision with a warning line (and a warnings field in
// --json), and refuses one built for a newer revision.
func TestValidateWarnsOfAnOlderRevisionAndRefusesANewerOne(t *testing.T) {
	// serial: it plants a revision in ext's registry (a package map)
	folder := func(revision string) (string, string) {
		parent := t.TempDir()
		dir := filepath.Join(parent, "hello")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ext.ManifestFile), []byte(`{"id": "hello", "version": "1.0.0",
  "name": "Hello", "description": "d", "icon": "icon.png",
  "services": {"hello": {"run": ["/bin/sh", "-c", "sleep infinity"]}},
  "provides": {"repo-host@1": {"service": "hello"`+revision+`}}}
`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "icon.png"), ext.PlaceholderIcon(), 0o644); err != nil {
			t.Fatal(err)
		}
		return parent, dir
	}
	t.Cleanup(ext.PlantRegistryRevision("repo-host@1", 2))
	parent, dir := folder("")
	code, out, errOut := validateRun(t, parent, dir)
	if code != 0 || !strings.Contains(out, "\nwarning: provides.repo-host@1: built for repo-host@1 revision 1, and this "+
		"abox") || !strings.Contains(out, "has revision 2, so it may lack the optional operations access, account. abox works without them") {
		t.Errorf("an older revision: %d\n%s\n%s", code, out, errOut)
	}
	code, out, _ = validateRun(t, parent, "--json", dir)
	var v struct {
		OK       bool     `json:"ok"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 || !v.OK || len(v.Warnings) != 1 {
		t.Errorf("--json: %d %v\n%s", code, err, out)
	}
	parent, dir = folder(`, "revision": 3`)
	code, out, errOut = validateRun(t, parent, dir)
	if code == 0 || !strings.Contains(out+errOut, "provides.repo-host@1.revision: built for repo-host@1 revision 3, and "+
		"this abox") || !strings.Contains(out+errOut, "has revision 2. Update abox") {
		t.Errorf("a newer revision: %d\n%s\n%s", code, out, errOut)
	}
}
