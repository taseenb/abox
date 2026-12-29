package exttree

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func listing(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		line := fmt.Sprintf("%s %v", filepath.ToSlash(rel), info.Mode())
		if info.Mode().IsRegular() {
			body, _ := os.ReadFile(p)
			line += " " + strings.TrimSpace(string(body))
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// A release tree (`git archive`) unpacks to 0755 or 0644 by execute bit, nothing else.
func TestUnpackWritesAGitArchiveWithItsModes(t *testing.T) {
	src := t.TempDir()
	for name, mode := range map[string]os.FileMode{"bin/abox": 0o755, "lib/install.sh": 0o755, "README.md": 0o644, "extensions/docker/extension.json": 0o600} {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name+"\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	git(t, src, "init", "-q")
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "tree")
	archive, err := exec.Command("git", "-C", src, "archive", "--format=tar.gz", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Unpack(sys.OSFS{NoSync: true}, bytes.NewReader(archive), dir, ReleaseLimits); err != nil {
		t.Fatal(err)
	}
	want := `README.md -rw-r--r-- README.md
bin drwxr-xr-x
bin/abox -rwxr-xr-x bin/abox
extensions drwxr-xr-x
extensions/docker drwxr-xr-x
extensions/docker/extension.json -rw-r--r-- extensions/docker/extension.json
lib drwxr-xr-x
lib/install.sh -rwxr-xr-x lib/install.sh`
	if got := listing(t, dir); got != want {
		t.Fatalf("unpacked:\n%s\nwant:\n%s", got, want)
	}
}

func TestUnpackRefusesWhatIsNotAPlainTreeOrOverItsLimits(t *testing.T) {
	file := func(name, body string) (*tar.Header, string) {
		return &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}, body
	}
	tarOf := func(entries ...any) []byte {
		var hs []*tar.Header
		var bodies []string
		for i := 0; i < len(entries); i += 2 {
			hs, bodies = append(hs, entries[i].(*tar.Header)), append(bodies, entries[i+1].(string))
		}
		return gzipTar(t, hs, bodies)
	}
	h, body := file("VERSION", "0.11.5\n")
	plain := ReleaseLimits
	small := func(change func(*Limits)) Limits { l := plain; change(&l); return l }
	for _, c := range []struct {
		name, want string
		data       []byte
		limits     Limits
	}{
		{"a link", "bin/evil is a link", tarOf(h, body, &tar.Header{Typeflag: tar.TypeSymlink, Name: "bin/evil", Linkname: "/etc/shadow"}, ""), plain},
		{"a hard link", "bin/evil is a link", tarOf(h, body, &tar.Header{Typeflag: tar.TypeLink, Name: "bin/evil", Linkname: "VERSION"}, ""), plain},
		{"a device", "dev is not a file or a folder", tarOf(h, body, &tar.Header{Typeflag: tar.TypeChar, Name: "dev"}, ""), plain},
		{"a pipe", "fifo is not a file or a folder", tarOf(h, body, &tar.Header{Typeflag: tar.TypeFifo, Name: "fifo"}, ""), plain},
		{"..", "leaves the tree", tarOf(h, body, &tar.Header{Typeflag: tar.TypeReg, Name: "../evil", Mode: 0o644}, "x"), plain},
		{"inside, then out", "leaves the tree", tarOf(h, body, &tar.Header{Typeflag: tar.TypeReg, Name: "bin/../../evil", Mode: 0o644}, "x"), plain},
		{"absolute", "an absolute path", tarOf(h, body, &tar.Header{Typeflag: tar.TypeReg, Name: "/etc/evil", Mode: 0o644}, "x"), plain},
		{"a name twice", "two entries named VERSION", tarOf(h, body, &tar.Header{Typeflag: tar.TypeReg, Name: "VERSION", Mode: 0o644}, "x"), plain},
		{"too many entries", "more than 1 files and folders", tarOf(h, body, &tar.Header{Typeflag: tar.TypeDir, Name: "bin/", Mode: 0o755}, ""),
			small(func(l *Limits) { l.Entries = 1 })},
		{"a file over its limit", "VERSION is larger than 0 MiB", tarOf(h, body), small(func(l *Limits) { l.File = 3 })},
		{"unpacks to more than its limit", ErrPlainSize.Error(), tarOf(file("big", strings.Repeat("x", 4096))), small(func(l *Limits) { l.Plain = 1024 })},
		{"packed larger than its limit", ErrPackedSize.Error(), tarOf(h, body), small(func(l *Limits) { l.Packed = 8 })},
		{"not gzip", ErrNotGzip.Error(), []byte("hello"), plain},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			err := Unpack(sys.OSFS{NoSync: true}, bytes.NewReader(c.data), dir, c.limits)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(dir), "evil")); err == nil {
				t.Fatal("a file was written outside the folder")
			}
		})
	}
}
