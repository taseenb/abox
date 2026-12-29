package backup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func stage(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func write(t *testing.T, dir string, files map[string]string, parts ...string) string {
	t.Helper()
	staging := stage(t, files)
	m := Manifest{Abox: "1.2.3", Kind: KindBox}
	for _, p := range parts {
		m.Parts = append(m.Parts, Part{Name: p})
	}
	dest := filepath.Join(dir, Name(dir, "abox", time.Unix(0, 0)))
	if err := Write(dest, staging, m); err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		if _, err := os.Stat(filepath.Join(staging, p)); err == nil {
			t.Fatalf("the staged part %s was not removed", p)
		}
	}
	return dest
}

func TestARoundTripKeepsThePartsAndTheirModes(t *testing.T) {
	dir := t.TempDir()
	dest := write(t, dir, map[string]string{"abox/admin/config.json": "{}", "ext/x/dump": "data", "credentials/abox-a.cred": "c"},
		"abox/admin", "ext/x", "credentials")
	a, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := a.Manifest.Part("ext/x"); !ok || p.Bytes != 4 || a.Manifest.Schema != Schema {
		t.Fatalf("manifest %+v", a.Manifest)
	}
	out := t.TempDir()
	if err := a.Extract(out, "ext/x"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "ext/x/dump")); string(b) != "data" {
		t.Fatalf("extracted %q", b)
	}
	if _, err := os.Stat(filepath.Join(out, "abox")); err == nil {
		t.Fatal("extracted a part that was not asked for")
	}
	if info, _ := os.Stat(filepath.Join(out, "ext/x/dump")); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestExtractLeavesRoomOnTheDisk(t *testing.T) {
	a, err := Open(write(t, t.TempDir(), map[string]string{"ext/x/a": "12345", "ext/x/b": "12345"}, "ext/x"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { free = Free })
	for space, fits := range map[int64]bool{10: false, 11: true} { // a tenth stays free
		free = func(string) (int64, error) { return space, nil }
		if err := a.Extract(t.TempDir()); (err == nil) != fits || err != nil && !strings.Contains(err.Error(), "has room for") {
			t.Errorf("%d bytes free: %v", space, err)
		}
	}
}

func TestOpenRefuses(t *testing.T) {
	for name, damage := range map[string]func(dest string){
		"no checksum": func(dest string) { os.Remove(dest + ".sha256") },
		"damaged":     func(dest string) { os.WriteFile(dest, []byte("not gzip"), 0o600) },
		"other name":  func(dest string) { os.WriteFile(dest+".sha256", []byte("00  other.tar.gz\n"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			dest := write(t, t.TempDir(), map[string]string{"ext/x/d": "1"}, "ext/x")
			damage(dest)
			if _, err := Open(dest); err == nil {
				t.Fatal("opened")
			}
		})
	}
}

func TestWriteRefusesALinkAndLeavesNothing(t *testing.T) {
	dir, staging := t.TempDir(), stage(t, map[string]string{"ext/x/d": "1"})
	if err := os.Symlink("/etc/passwd", filepath.Join(staging, "ext/x/link")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "abox-1.tar.gz")
	if err := Write(dest, staging, Manifest{Parts: []Part{{Name: "ext/x"}}}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

func TestPruneKeepsOneAndCleanTakesWhatADeadRunLeft(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"abox-20261121T033000Z.tar.gz", "abox-20261121T033000Z.tar.gz.sha256", "abox-20261121T033000Z.1.tar.gz",
		"abox-20261121T033000Z.1.tar.gz.sha256", "hindsight", "abox-3.tar.gz.partial", ".staging-3"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	if got := Newest(dir, "abox"); got != filepath.Join(dir, "abox-20261121T033000Z.1.tar.gz") { // the second in that second
		t.Fatalf("newest %s", got)
	}
	if err := Prune(dir, "abox", Newest(dir, "abox")); err != nil {
		t.Fatal(err)
	}
	if err := Clean(dir); err != nil {
		t.Fatal(err)
	}
	var left []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != "abox-20261121T033000Z.1.tar.gz abox-20261121T033000Z.1.tar.gz.sha256 hindsight" {
		t.Fatalf("left %v", left)
	}
}

func TestNameNeverTakesAnExistingOne(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2026, 11, 21, 3, 30, 0, 0, time.UTC)
	first := Name(dir, "abox", at)
	os.WriteFile(filepath.Join(dir, first), nil, 0o600)
	if first != "abox-20261121T033000Z.tar.gz" || Name(dir, "abox", at) != "abox-20261121T033000Z.1.tar.gz" {
		t.Fatalf("names %s, %s", first, Name(dir, "abox", at))
	}
}

// Archives of two folders and prefixes sort by the time each was made: the name's stamp, the manifest's time for a
// renamed one, never the file's own time when one of them records it.
func TestNewestFirstOrdersByTheTimeAnArchiveWasMade(t *testing.T) {
	box, own := t.TempDir(), t.TempDir()
	archive := func(dir, name, made string) string {
		p := filepath.Join(dir, name)
		if err := Write(p, t.TempDir(), Manifest{Kind: KindBox, CreatedAt: made}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	want := []string{
		archive(own, "final-20261121T060000Z.tar.gz", "2026-11-21T06:00:00Z"),
		archive(box, "abox-renamed.tar.gz", "2026-11-21T05:00:00Z"),
		archive(own, "x-20261121T040000Z.1.tar.gz", "2026-11-21T04:00:00Z"),
		archive(own, "x-20261121T040000Z.tar.gz", "2026-11-21T04:00:00Z"),
		archive(box, "abox-20261121T030000Z.tar.gz", "2026-11-21T03:00:00Z"),
	}
	for i, p := range want { // the files' own times say the reverse
		at := time.Date(2027, 1, 1, i, 0, 0, 0, time.UTC)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := NewestFirst([]string{want[4], want[1], want[3], want[0], want[2]}); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
