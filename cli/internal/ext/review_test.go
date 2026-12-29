package ext

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An outside tree is text only (a binary is refused, named); a text file a person cannot review is a note, not a
// refusal.
func TestAnOutsideTreeIsTextOnlyAndItsUnreviewableFilesAreFlagged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "hello")
	files := outsideHello()
	files["lib/setup"] = append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 64)...)
	files["lib/latin1.txt"] = []byte("caf\xe9\n")
	if _, problems := loadOutside(t, files); !slices.Equal(problems, []string{
		"extension hello: lib/latin1.txt is not text (UTF-8 with no NUL): an extension's tree is text only but its icon (a binary it needs is a files[] download with its url and sha256)",
		"extension hello: lib/setup is not text (UTF-8 with no NUL): an extension's tree is text only but its icon (a binary it needs is a files[] download with its url and sha256)",
	}) {
		t.Errorf("a tree with a binary and a Latin-1 file: %q", problems)
	}

	files = outsideHello()
	files["dist/app.js"] = append(bytes.Repeat([]byte("x"), 48211), "\n"+strings.Repeat("y\n", 200<<10)...)
	files["docs/big.md"] = bytes.Repeat([]byte("a line of a long document\n"), 11<<10)
	files["hooks/up"] = []byte("#!/bin/sh\n" + strings.Repeat("z", 1001) + "\n")
	files["notes/fine.md"] = []byte(strings.Repeat("é", 1000) + "\n")
	v := ValidateOutside(FilesReader(root, files), root, []string{"docker"})
	if !v.OK || !slices.Equal(v.Notes, []string{
		"dist/app.js is hard to review: over 256 KiB, a line of 48,211 characters",
		"docs/big.md is hard to review: over 256 KiB",
		"hooks/up is hard to review: a line of 1,001 characters",
	}) {
		t.Errorf("flagged, not refused: %+v", v)
	}
}

func TestUnreviewableSaysWhy(t *testing.T) {
	for _, c := range []struct {
		data []byte
		want string
	}{
		{[]byte("short\n"), ""},
		{[]byte(strings.Repeat("x", 1000)), ""},
		{[]byte(strings.Repeat("x", 1234567)), "over 256 KiB, a line of 1,234,567 characters"},
		{bytes.Repeat([]byte("ab\n"), 90<<10), "over 256 KiB"},
	} {
		if got := Unreviewable(c.data); got != c.want {
			t.Errorf("%d bytes: %q, want %q", len(c.data), got, c.want)
		}
	}
}
