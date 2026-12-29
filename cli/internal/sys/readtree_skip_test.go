package sys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Skipped names take no room in a listing: past the limit the read still ends with ErrTreeLimit, the skips bounded.
func TestReadTreeSkippedNamesNeverShortenAListing(t *testing.T) {
	dots := func(name string) bool { return strings.HasPrefix(filepath.Base(name), ".") }
	folder := func(t *testing.T, dotted, plain int) string {
		dir := t.TempDir()
		for i := 0; i < dotted; i++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf(".d%03d", i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < plain; i++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d", i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	entries, err := OSFS{}.ReadTree(folder(t, 30, 5), TreeLimits{Entries: 10, Bytes: 1 << 20, Skip: dots})
	if err != nil || entryNames(entries) != "f000 f001 f002 f003 f004" {
		t.Fatalf("%v, %q", err, entryNames(entries))
	}
	if _, err := (OSFS{}).ReadTree(folder(t, 30, 12), TreeLimits{Entries: 10, Bytes: 1 << 20, Skip: dots}); !errors.Is(err, ErrTreeLimit) {
		t.Fatalf("over the limit: %v", err)
	}
	listed := 0
	testHookListed = func(name string, names int) { listed += names }
	defer func() { testHookListed = nil }()
	if _, err := (OSFS{}).ReadTree(folder(t, 400, 1), TreeLimits{Entries: 10, Bytes: 1 << 20, Skip: dots}); !errors.Is(err, ErrTreeLimit) {
		t.Fatalf("too many skipped names: %v", err)
	}
	if listed > 10*skippedPerEntry+11 {
		t.Fatalf("listed %d names for a limit of 10 entries", listed)
	}
}
