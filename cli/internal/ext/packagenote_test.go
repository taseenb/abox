package ext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// An extension's package note names only files that exist: a path is the extension's own, or the repository's when it
// starts with a top folder (runner/tsconfig.json).
func TestThePackageNotesNameFilesThatExist(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	notes, err := filepath.Glob(filepath.Join(root, "extensions", "*", "package.json"))
	if err != nil || len(notes) == 0 {
		t.Fatalf("no package notes (%v)", err)
	}
	named := regexp.MustCompile(`(?:^|[\s(])((?:[a-z_-]+/)*[a-z_-]+\.json)\b`)
	for _, note := range notes {
		data, err := os.ReadFile(note)
		if err != nil {
			t.Fatal(err)
		}
		var pkg struct{ Description string }
		if err := json.Unmarshal(data, &pkg); err != nil {
			t.Fatalf("%s: %v", note, err)
		}
		for _, m := range named.FindAllStringSubmatch(pkg.Description, -1) {
			own, repo := filepath.Join(filepath.Dir(note), m[1]), filepath.Join(root, m[1])
			if _, err := os.Stat(own); err != nil {
				if _, err := os.Stat(repo); err != nil {
					t.Errorf("%s names %s, which does not exist", note, m[1])
				}
			}
		}
	}
}
