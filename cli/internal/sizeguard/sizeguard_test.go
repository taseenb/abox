// Package sizeguard holds the 500-line rule for cli/'s production Go: files already over it are listed at their count
// and may shrink (lower it here), never grow; no other file may pass 500 (runner/test/source-size.test.ts is the
// TypeScript side).
package sizeguard

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const limit = 500

var over = map[string]int{
	"internal/adminfiles/prompts.go":     603,
	"internal/apply/coreunits.go":        567,
	"internal/apply/plan.go":             634,
	"internal/box/config.go":             701,
	"internal/box/providers.go":          543,
	"internal/diag/checks_foundation.go": 756,
	"internal/diag/checks_phase2.go":     670,
	"internal/ext/compose.go":            671,
	"internal/ext/journal.go":            566,
	"internal/ext/manifest.go":           729,
	"internal/extflow/extflow.go":        632,
	"internal/life/adminconfig.go":       525,
	"internal/life/install.go":           1054,
	"internal/life/preflight.go":         548,
	"internal/mask/mask.go":              522,
	"internal/ops/config.go":             575,
}

// grown names each production .go file under root over its cap: its listed count, else limit.
func grown(root string, listed map[string]int) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || (strings.HasPrefix(d.Name(), ".") && path != root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		most, ok := listed[rel]
		if !ok {
			most = limit
		}
		if lines := bytes.Count(data, []byte("\n")); lines > most {
			out = append(out, fmt.Sprintf("%s: %d lines (at most %d)", rel, lines, most))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func TestNoGoSourceGrowsPastItsCap(t *testing.T) {
	found, err := grown("../..", over)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("%s: split it, or lower nothing: the list only shrinks", f)
	}
}

func TestAnUnlistedFileOver500LinesFails(t *testing.T) {
	root := t.TempDir()
	write := func(name string, lines int) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Repeat("//\n", lines)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.go", 500)
	write("big.go", 501)
	write("listed.go", 600)
	write("big_test.go", 900)
	found, err := grown(root, map[string]int{"listed.go": 600})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"big.go: 501 lines (at most 500)"}; fmt.Sprint(found) != fmt.Sprint(want) {
		t.Fatalf("got %q, want %q", found, want)
	}
	if found, _ := grown(root, map[string]int{"listed.go": 599}); len(found) != 2 {
		t.Fatalf("a listed file past its count passed: %q", found)
	}
}
