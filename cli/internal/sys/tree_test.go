package sys

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

var bigLimits = TreeLimits{Entries: 1000, Bytes: 1 << 20}

const rootSecret = "TOP-SECRET-OF-ROOT"

func tree(t *testing.T) (dir, outside string) {
	t.Helper()
	base := t.TempDir()
	dir, outside = filepath.Join(base, "tree"), filepath.Join(base, "outside")
	for name, body := range map[string]string{
		"tree/index.html":         "<html></html>",
		"tree/assets/app.js":      "console.log(1)",
		"tree/assets/sub/deep.js": "deep",
		"outside/secret.js":       rootSecret,
		"outside/more/secret.js":  rootSecret,
	} {
		p := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, outside
}

func entryNames(entries []TreeEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return strings.Join(out, " ")
}

func TestReadTreeReadsWhatIsThere(t *testing.T) {
	dir, _ := tree(t)
	if err := os.Symlink("../index.html", filepath.Join(dir, "assets", "link.js")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, "assets", "app.js"), filepath.Join(dir, "assets", "copy.js")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := OSFS{}.ReadTree(dir, bigLimits)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := entryNames(entries), "assets assets/app.js assets/copy.js assets/link.js assets/sub assets/sub/deep.js index.html pipe"; got != want {
		t.Fatalf("entries %q, want %q", got, want)
	}
	by := map[string]TreeEntry{}
	for _, e := range entries {
		by[e.Name] = e
	}
	if e := by["assets/app.js"]; !e.Mode.IsRegular() || string(e.Data) != "console.log(1)" || e.Size != 14 || e.Link != "" {
		t.Errorf("a file: %+v", e)
	}
	if e := by["assets/copy.js"]; !e.Mode.IsRegular() || e.Link != "assets/app.js" || e.Data != nil {
		t.Errorf("the second name of a hard-linked file: %+v", e)
	}
	if e := by["assets/link.js"]; e.Mode&fs.ModeSymlink == 0 || e.Link != "../index.html" || e.Data != nil {
		t.Errorf("a link: %+v", e)
	}
	if e := by["pipe"]; e.Mode&fs.ModeNamedPipe == 0 || e.Data != nil {
		t.Errorf("a pipe is reported, never opened: %+v", e)
	}
	if e := by["assets"]; !e.Mode.IsDir() {
		t.Errorf("a directory: %+v", e)
	}
}

func TestReadTreeStopsAtItsLimits(t *testing.T) {
	dir, _ := tree(t)
	entries, err := OSFS{}.ReadTree(dir, TreeLimits{Entries: 2, Bytes: 1 << 20})
	if !errors.Is(err, ErrTreeLimit) || entryNames(entries) != "assets assets/app.js assets/sub" {
		t.Fatalf("entries: %v %q", err, entryNames(entries))
	}
	entries, err = OSFS{}.ReadTree(dir, TreeLimits{Entries: 100, Bytes: 16})
	if !errors.Is(err, ErrTreeLimit) || entryNames(entries) != "assets assets/app.js assets/sub assets/sub/deep.js" {
		t.Fatalf("bytes: %v %q", err, entryNames(entries))
	}
	if last := entries[len(entries)-1]; last.Size != 4 || last.Data != nil {
		t.Fatalf("the file over the limit has its size and no content: %+v", last)
	}
}

func TestReadTreeListsNoMoreNamesThanItsLimitAllows(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 500; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.js", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	most := 0
	testHookListed = func(name string, names int) { most = max(most, names) }
	defer func() { testHookListed = nil }()
	entries, err := OSFS{}.ReadTree(dir, TreeLimits{Entries: 10, Bytes: 1 << 20})
	if !errors.Is(err, ErrTreeLimit) || len(entries) != 11 {
		t.Fatalf("%v, %d entries", err, len(entries))
	}
	if most > 11 {
		t.Fatalf("listed %d names for a limit of 10 entries", most)
	}
	entries, err = OSFS{}.ReadTree(dir, TreeLimits{Entries: 500, Bytes: 1 << 20})
	if err != nil || len(entries) != 500 || entries[0].Name != "f000.js" || entries[499].Name != "f499.js" {
		t.Fatalf("%v, %d entries", err, len(entries))
	}
}

// The agent swaps an entry between root's look and read: no byte from outside the tree comes back.
func TestReadTreeNeverReadsWhatWasSwappedIn(t *testing.T) {
	swaps := []struct {
		name  string
		entry string
		swap  func(t *testing.T, dir, outside string)
	}{
		{"a directory for a link out of the tree", "assets", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "assets"), func(p string) error { return os.Symlink(outside, p) })
		}},
		{"a directory for a relative link out of the tree", "assets/sub", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "assets", "sub"), func(p string) error { return os.Symlink("../../outside/more", p) })
		}},
		{"a file for a link out of the tree", "assets/app.js", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "assets", "app.js"), func(p string) error { return os.Symlink(filepath.Join(outside, "secret.js"), p) })
		}},
		{"a directory for a link inside the tree", "assets/sub", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "assets", "sub"), func(p string) error { return os.Symlink("..", p) })
		}},
		{"a file for another file of the same size", "index.html", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "index.html"), func(p string) error { return os.WriteFile(p, []byte("<HTML></HTML>"), 0o644) })
		}},
		{"a file for a pipe", "assets/app.js", func(t *testing.T, dir, outside string) {
			replace(t, filepath.Join(dir, "assets", "app.js"), func(p string) error { return syscall.Mkfifo(p, 0o644) })
		}},
	}
	for _, c := range swaps {
		t.Run(c.name, func(t *testing.T) {
			dir, outside := tree(t)
			done := false
			testHookBeforeOpen = func(name string) {
				if name == c.entry && !done {
					done = true
					c.swap(t, dir, outside)
				}
			}
			defer func() { testHookBeforeOpen = nil }()
			entries, err := OSFS{}.ReadTree(dir, bigLimits)
			if !done {
				t.Fatal("the swap never happened: the hook is not between the look and the open")
			}
			for _, e := range entries {
				if bytes.Contains(e.Data, []byte(rootSecret)) {
					t.Fatalf("read %s from outside the tree through %s", rootSecret, e.Name)
				}
			}
			if err == nil {
				t.Fatalf("a tree that changed while it was read was read whole: %q", entryNames(entries))
			}
			t.Logf("refused: %v", err)
		})
	}
}

func replace(t *testing.T, p string, make func(p string) error) {
	t.Helper()
	tmp := p + ".swap"
	if err := make(tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
}

func TestReadTreeNeverLooksAtWhatItSkips(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"keep/a", ".git/objects/x", ".git/config", "b"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var opened []string
	testHookBeforeOpen = func(name string) { opened = append(opened, name) }
	defer func() { testHookBeforeOpen = nil }()
	entries, err := OSFS{}.ReadTree(dir, TreeLimits{Entries: 3, Bytes: 1 << 20, Skip: func(name string) bool { return strings.HasPrefix(name, ".") }})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if fmt.Sprint(names) != "[b keep keep/a]" || fmt.Sprint(opened) != "[b keep keep/a]" {
		t.Fatalf("read %v, opened %v", names, opened)
	}
}
