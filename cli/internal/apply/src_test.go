package apply

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ABOX_SRC is the release tree's one hand-over. bin/abox sets it; the only Go that sets it is the
// outside upgrade, which runs the target tree's binary as that tree's bin/abox would. No other production file does.
func TestNoProductionFileSetsAboxSrc(t *testing.T) {
	root := filepath.Join("..", "..")
	sets := regexp.MustCompile(`Setenv\(\s*"ABOX_SRC"|"ABOX_SRC="`)
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if sets.Match(b) {
			rel, _ := filepath.Rel(root, p)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(found, " ") != "internal/life/upgrade_outside.go" {
		t.Fatalf("ABOX_SRC is set by %v; bin/abox and the outside upgrade alone set it", found)
	}
}
