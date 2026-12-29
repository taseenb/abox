package ext

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func addOutside(t *testing.T, cat, folder string, files map[string][]byte) string {
	t.Helper()
	tree := filepath.Join(cat, folder, OutsideTree)
	for name, data := range files {
		p := filepath.Join(tree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(cat, folder, SourceFile), `{"v": 1, "kind": "git", "location": "https://example.com/x", "ref": "v1",
  "commit": "0123456789abcdef0123456789abcdef01234567", "digest": "`+DigestFiles(files)+`", "files": 1, "bytes": 1,
  "added_at": "2026-11-19T00:00:00Z", "added_by": "admin", "via": "cli"}`)
	return tree
}

func small(id string, extra string) map[string][]byte {
	return map[string][]byte{"extension.json": []byte(`{"id": "` + id + `", "version": "1.0.0", "name": "N", "description": "d", "icon": "icon.png"` + extra + `}`),
		"icon.png": PlaceholderIcon()}
}

func entryByID(entries []OutsideEntry, id string) *OutsideEntry {
	for i := range entries {
		if entries[i].ID == id {
			return &entries[i]
		}
	}
	return nil
}

func TestReadOutsideLoadsEachEntry(t *testing.T) {
	cat := t.TempDir()
	tree := addOutside(t, cat, "hello", outsideHello())
	if err := os.MkdirAll(filepath.Join(cat, StagedDir, "abc", OutsideTree), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cat, "notes.txt"), "not an entry")
	entries := ReadOutside(osReader(), cat, []string{"docker"})
	if len(entries) != 1 {
		t.Fatalf("entries: %+v", entries)
	}
	e := entries[0]
	if e.ID != "hello" || e.Problems != nil || e.Manifest == nil || e.Manifest.Dir != tree || e.Manifest.Origin != OriginOutside ||
		e.Manifest.Source == nil || e.Manifest.Source.Digest != DigestFiles(outsideHello()) || e.Source != e.Manifest.Source {
		t.Fatalf("%+v", e)
	}
	if entries := ReadOutside(osReader(), filepath.Join(cat, "none"), nil); len(entries) != 0 {
		t.Errorf("a missing catalog: %+v", entries)
	}
}

func TestReadOutsideSaysWhatKeepsAnEntryOut(t *testing.T) {
	cases := []struct {
		name, folder, want string
		change             func(t *testing.T, entry string)
	}{
		{"a folder not named after its id", "other", `id "hello" differs from its folder "other"`, nil},
		{"a tree changed since it was approved", "hello", "its tree changed since it was approved", func(t *testing.T, entry string) {
			write(t, filepath.Join(entry, OutsideTree, "data", "backup"), "#!/bin/sh\necho changed\n")
		}},
		{"no source.json", "hello", "source.json: ", func(t *testing.T, entry string) {
			if err := os.Remove(filepath.Join(entry, SourceFile)); err != nil {
				t.Fatal(err)
			}
		}},
		{"a source.json of another kind", "hello", `source.json: kind "svn" is not dir, zip or git`, func(t *testing.T, entry string) {
			data, _ := os.ReadFile(filepath.Join(entry, SourceFile))
			write(t, filepath.Join(entry, SourceFile), strings.Replace(string(data), `"git"`, `"svn"`, 1))
		}},
		{"a link in the tree", "hello", "not a regular file", func(t *testing.T, entry string) {
			if err := os.Symlink("/etc/passwd", filepath.Join(entry, OutsideTree, "data", "x")); err != nil {
				t.Fatal(err)
			}
		}},
		{"no tree", "hello", "cannot read", func(t *testing.T, entry string) {
			if err := os.RemoveAll(filepath.Join(entry, OutsideTree)); err != nil {
				t.Fatal(err)
			}
		}},
		{"an outside rule", "hello", `id "hello" is abox's own extension's`, nil}, // own below
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cat := t.TempDir()
			addOutside(t, cat, c.folder, outsideHello())
			if c.change != nil {
				c.change(t, filepath.Join(cat, c.folder))
			}
			own := []string{"docker"}
			if strings.Contains(c.want, "abox's own") {
				own = []string{"hello"}
			}
			entries := ReadOutside(osReader(), cat, own)
			if len(entries) != 1 || entries[0].ID != c.folder || !strings.Contains(strings.Join(entries[0].Problems, "\n"), c.want) {
				t.Fatalf("want %q: %+v", c.want, entries)
			}
		})
	}
}

// Trees are cached for the process, keyed by their entries' sizes and times.
func TestReadOutsideReadsATreeAgainWhenItChanges(t *testing.T) {
	cat := t.TempDir()
	addOutside(t, cat, "hello", outsideHello())
	if e := ReadOutside(osReader(), cat, nil); len(e) != 1 || e[0].Problems != nil {
		t.Fatalf("%+v", e)
	}
	write(t, filepath.Join(cat, "hello", OutsideTree, "data", "backup"), "#!/bin/sh\necho a longer hook\n")
	if e := ReadOutside(osReader(), cat, nil); len(e) != 1 || !strings.Contains(strings.Join(e[0].Problems, "\n"), "changed since") {
		t.Fatalf("a changed tree read from the cache: %+v", e)
	}
}

// A tree is kept for the process only when every entry is Settled: a write in the clock's tick of the read that keyed
// it keeps its size and time (here: the same size, its time set back), so a fresh tree is read again each time.
func TestReadOutsideKeepsOnlyASettledTree(t *testing.T) {
	for _, c := range []struct {
		name string
		age  time.Duration
		kept bool
	}{{"fresh", 0, false}, {"settled", time.Minute, true}} {
		t.Run(c.name, func(t *testing.T) {
			cat := t.TempDir()
			tree := addOutside(t, cat, "hello", outsideHello())
			at := time.Now().Add(-c.age)
			touch := func() {
				err := filepath.WalkDir(tree, func(p string, _ fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					return os.Chtimes(p, at, at)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			touch()
			if e := ReadOutside(osReader(), cat, nil); len(e) != 1 || e[0].Problems != nil {
				t.Fatalf("%+v", e)
			}
			hook := filepath.Join(tree, "data", "backup")
			write(t, hook, "#!/bin/Sh\n") // the same size as the approved one
			touch()
			e := ReadOutside(osReader(), cat, nil)
			if changed := len(e) == 1 && strings.Contains(strings.Join(e[0].Problems, "\n"), "changed since"); changed == c.kept {
				t.Fatalf("read again %v, want %v: %+v", changed, !c.kept, e)
			}
		})
	}
}

func TestAdmitTakesWhatMayJoinTheCatalog(t *testing.T) {
	own := Catalog{
		"docker": {ID: "docker", Origin: OriginAbox},
		"mise":   {ID: "mise", Origin: OriginAbox, Files: []File{{Source: "f", Target: "~/.config/shared.toml", Mode: "0644"}}},
	}
	entry := func(id, extra string) OutsideEntry {
		files := small(id, extra)
		files["f"] = []byte("x")
		m, problems := LoadOutside(FilesReader("/t/"+id, files), "/t/"+id, nil)
		if problems != nil {
			t.Fatal(problems)
		}
		return OutsideEntry{ID: id, Manifest: m}
	}
	broken := OutsideEntry{ID: "broken", Problems: []string{"extension broken: its tree changed since it was approved"}}
	entries := []OutsideEntry{
		entry("needs-docker", `, "requires": ["docker"]`),
		entry("aaa", `, "requires": ["zzz"]`), // zzz comes after it: admitted at the second pass
		entry("zzz", ``),
		entry("orphan", `, "requires": ["nowhere"]`),
		entry("cycle-a", `, "requires": ["cycle-b"]`),
		entry("cycle-b", `, "requires": ["cycle-a"]`),
		broken,
	}
	entries = append(entries, entry("shares", `, "files": [{"source": "f", "target": "~/.config/shared.toml", "mode": "0644"}]`))
	cat := Catalog{}
	for id, m := range own {
		cat[id] = m
	}
	out := cat.Admit(entries)
	if got := cat.IDs(); !slices.Equal(got, []string{"aaa", "docker", "mise", "needs-docker", "zzz"}) {
		t.Errorf("admitted: %v", got)
	}
	for id, want := range map[string]string{
		"orphan":  "extension orphan: requires nowhere, which is not in the catalog",
		"cycle-a": "extension cycle-a: requires cycle-b, which is not in the catalog",
		"broken":  "its tree changed since it was approved",
		"shares":  `"~/.config/shared.toml" is declared by`,
	} {
		e := entryByID(out, id)
		if e == nil || !strings.Contains(strings.Join(e.Problems, "\n"), want) {
			t.Errorf("%s: want %q: %+v", id, want, e)
		}
	}
	for _, id := range []string{"aaa", "needs-docker", "zzz"} {
		if e := entryByID(out, id); e == nil || e.Problems != nil {
			t.Errorf("%s: %+v", id, e)
		}
	}
}
