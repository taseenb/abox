package repoflow_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// A project's name may not be an installed extension's command word (abox NAME keeps one meaning): the words come from
// the box's record of its installed manifests, and the refusal names the extension and the command that lists them.
func TestAProjectNameIsNoExtensionsWord(t *testing.T) {
	manifest, err := os.ReadFile("../extsetup/testdata/acme/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	instance := filepath.Join(t.TempDir(), "instance.json")
	record := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"acme": {"v": 3, "origin": "outside", "version": "1.0.0", ` +
		`"options_hash": "sha256:x", "status": "installed", "manifest": ` + string(manifest) + `}}}`
	if err := os.WriteFile(instance, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	words := repoflow.ExtensionWords(os.ReadFile, box.Paths{Instance: instance})
	if len(words) != 1 || words["acme"] != "acme" {
		t.Fatalf("%v", words)
	}
	want := "acme is the command word of the extension acme (abox acme), so it cannot name a project. Choose another name; abox ext words lists the words."
	if _, err := repoflow.WithProject(map[string]any{}, repoflow.NewProject{Name: "acme", Words: words}, "admin.json"); err == nil || err.Error() != want {
		t.Fatalf("add: %v", err)
	}
	if got := repoflow.ExtensionWords(os.ReadFile, box.Paths{Instance: filepath.Join(t.TempDir(), "none")}); len(got) != 0 {
		t.Fatalf("no record: %v", got)
	}
}
