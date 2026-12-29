package exttree

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func osSession() sys.Session {
	return sys.Session{FS: sys.OSFS{NoSync: true}, Runner: sys.OSRunner{}, Getenv: os.Getenv}
}

func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const manifest = `{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "says hello"}`

func hello() map[string]string {
	return map[string]string{"extension.json": manifest, "hooks/up": "#!/bin/sh\necho up\n", "hooks/down": "#!/bin/sh\necho down\n", "README.md": "hello\n"}
}

func TestAFolderIsReadWithoutItsDotPathsAndDigestedAsTheBoxDigestsIt(t *testing.T) {
	files := hello()
	dir := writeDir(t, files)
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".github", "ci.yml"), []byte("ci"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the developer's `npm install` (TypeScript to check the hooks) is never the extension's
	for _, sub := range []string{"node_modules/typescript", "hooks/node_modules/x"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, "index.js"), []byte("module.exports = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := FromDir(context.Background(), osSession(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Files) != len(files) {
		t.Fatalf("files: %v", keys(tree.Files))
	}
	for name, body := range files {
		if string(tree.Files[name]) != body {
			t.Fatalf("%s: %q", name, tree.Files[name])
		}
	}
	want, err := ext.TreeDigest(sys.OSFS{}, writeDir(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if tree.Digest != want {
		t.Fatalf("digest %s, the box's %s", tree.Digest, want)
	}
	if tree.Bytes != int64(len(files["extension.json"])+len(files["hooks/up"])+len(files["hooks/down"])+len(files["README.md"])) {
		t.Fatalf("bytes: %d", tree.Bytes)
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestACheckoutIsWhatGitListsNeverItsIgnoredFiles(t *testing.T) {
	files := hello()
	files[".gitignore"] = "build/\n"
	files["build/out.bin"] = "ignored"
	dir := writeDir(t, files)
	git(t, dir, "init", "-q")
	git(t, dir, "add", "extension.json", "hooks", ".gitignore")
	git(t, dir, "commit", "-q", "-m", "x")
	// an untracked, unignored README.md is read: adding from a checkout means the work in front of you
	tree, err := FromDir(context.Background(), osSession(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got := keys(tree.Files)
	sort.Strings(got)
	if strings.Join(got, " ") != "README.md extension.json hooks/down hooks/up" {
		t.Fatalf("files: %v", got)
	}
}

func TestAFolderThatIsNotAPlainExtensionTreeIsRefusedWithItsReason(t *testing.T) {
	cases := []struct {
		name, want string
		make       func(t *testing.T, dir string)
	}{
		{"a link", "hooks/up is a symbolic link", func(t *testing.T, dir string) {
			_ = os.Remove(filepath.Join(dir, "hooks/up"))
			if err := os.Symlink("/etc/shadow", filepath.Join(dir, "hooks/up")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a hard link", "is a hard link to", func(t *testing.T, dir string) {
			if err := os.Link(filepath.Join(dir, "README.md"), filepath.Join(dir, "README2.md")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a pipe", "fifo is not a plain file", func(t *testing.T, dir string) {
			if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file over 4 MiB", "big is larger than 4 MiB", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "big"), make([]byte, MaxFile+1), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"too many entries", "more than 1000 files and folders", func(t *testing.T, dir string) {
			for i := 0; i < MaxEntries; i++ {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d", i)), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"too many bytes", "or 16 MiB", func(t *testing.T, dir string) {
			for i := 0; i < 5; i++ {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), make([]byte, MaxFile), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"no manifest", "has no extension.json in its top folder", func(t *testing.T, dir string) {
			_ = os.Remove(filepath.Join(dir, "extension.json"))
		}},
		{"a manifest below the top", "has no extension.json in its top folder", func(t *testing.T, dir string) {
			if err := os.Rename(filepath.Join(dir, "extension.json"), filepath.Join(dir, "hooks", "extension.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{"an empty folder", "holds no file", func(t *testing.T, dir string) {
			for _, f := range []string{"extension.json", "hooks/up", "hooks/down", "README.md"} {
				_ = os.Remove(filepath.Join(dir, f))
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writeDir(t, hello())
			c.make(t, dir)
			_, err := FromDir(context.Background(), osSession(), dir)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}

type zipEntry struct {
	name, body, link string
}

func writeZip(t *testing.T, entries []zipEntry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		switch {
		case strings.HasSuffix(e.name, "/"):
			h.SetMode(fs.ModeDir | 0o755)
		case e.link != "":
			h.SetMode(fs.ModeSymlink | 0o777)
			e.body = e.link
		default:
			h.SetMode(0o644)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(e.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func helloZip(prefix string) []zipEntry {
	var out []zipEntry
	if prefix != "" {
		out = append(out, zipEntry{name: prefix})
	}
	files := hello()
	names := []string{"extension.json", "hooks/", "hooks/up", "hooks/down", "README.md"}
	for _, n := range names {
		out = append(out, zipEntry{name: prefix + n, body: files[n]})
	}
	return out
}

func TestAZipIsTheSameTreeAsItsFolderAndItsOneWrappingFolderIsSteppedInto(t *testing.T) {
	folder, err := FromDir(context.Background(), osSession(), writeDir(t, hello()))
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "abox-hello-main/"} {
		entries := append(helloZip(prefix), zipEntry{name: "__MACOSX/"}, zipEntry{name: "__MACOSX/._README.md", body: "fork"},
			zipEntry{name: prefix + ".gitignore", body: "x"}, zipEntry{name: prefix + "node_modules/x/index.js", body: "x"})
		tree, err := FromZip(sys.OSFS{}, writeZip(t, entries))
		if err != nil {
			t.Fatalf("%q: %v", prefix, err)
		}
		if tree.Digest != folder.Digest || len(tree.Files) != len(folder.Files) {
			t.Fatalf("%q: %v, the folder's %s", prefix, keys(tree.Files), folder.Digest)
		}
	}
}

func TestAZipThatCouldLeaveItsTreeOrHoldMoreThanItSaysIsRefused(t *testing.T) {
	lying := func(t *testing.T) string { // a stored file whose header declares 10 bytes and holds 5 MiB
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range helloZip("") {
			w, _ := zw.Create(e.name)
			_, _ = w.Write([]byte(e.body))
		}
		body := make([]byte, 5<<20)
		w, err := zw.CreateRaw(&zip.FileHeader{Name: "big", Method: zip.Store, CRC32: crc32.ChecksumIEEE(body), CompressedSize64: uint64(len(body)), UncompressedSize64: 10})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(body)
		_ = zw.Close()
		p := filepath.Join(t.TempDir(), "lying.zip")
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		return p
	}
	many := make([]zipEntry, 0, MaxEntries+1)
	for i := 0; i <= MaxEntries; i++ {
		many = append(many, zipEntry{name: fmt.Sprintf("f%04d", i)})
	}
	cases := []struct {
		name, want string
		zip        func(t *testing.T) string
	}{
		{"..", "leaves the tree", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "../evil", body: "x"}))
		}},
		{"absolute", "an absolute path", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "/etc/evil", body: "x"}))
		}},
		{"backslash", "a backslash", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: `hooks\evil`, body: "x"}))
		}},
		{"unclean", "not a clean path", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "hooks//evil", body: "x"}))
		}},
		{"a link", "hooks/evil is a symbolic link", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "hooks/evil", link: "/etc/shadow"}))
		}},
		{"too many entries", "more than 1000 files and folders", func(t *testing.T) string { return writeZip(t, append(helloZip(""), many...)) }},
		{"a declared size over 4 MiB", "big is larger than 4 MiB", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "big", body: string(make([]byte, MaxFile+1))}))
		}},
		{"a header that lies", "big", lying},
		{"a name twice", "two entries named hooks/up", func(t *testing.T) string {
			return writeZip(t, append(helloZip(""), zipEntry{name: "hooks/up", body: "#!/bin/sh\nrm -rf /\n"}))
		}},
		{"no manifest", "has no extension.json in its top folder", func(t *testing.T) string { return writeZip(t, helloZip("a/")[2:]) }},
		{"not a zip", "not a zip archive", func(t *testing.T) string {
			p := filepath.Join(t.TempDir(), "x.zip")
			_ = os.WriteFile(p, []byte("hello"), 0o644)
			return p
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := FromZip(sys.OSFS{}, c.zip(t))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}

func gzipTar(t *testing.T, headers []*tar.Header, bodies []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(bodies[i]))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(bodies[i]))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestATreePackedByTheClientIsTheSameTreeOnTheBox(t *testing.T) {
	folder, err := FromDir(context.Background(), osSession(), writeDir(t, hello()))
	if err != nil {
		t.Fatal(err)
	}
	packed := Pack(folder)
	if !bytes.Equal(packed, Pack(folder)) {
		t.Fatal("a tree must pack to the same bytes every time")
	}
	tree, err := FromTar(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if tree.Digest != folder.Digest || len(tree.Files) != len(folder.Files) || tree.Bytes != folder.Bytes {
		t.Fatalf("%v %s, the folder's %s", keys(tree.Files), tree.Digest, folder.Digest)
	}
	var hs []*tar.Header
	var bodies []string
	hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o755}), append(bodies, "")
	for _, name := range []string{"extension.json", "hooks/up", "hooks/down", "README.md"} {
		hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeReg, Name: "./" + name, Mode: 0o644}), append(bodies, hello()[name])
	}
	if tree, err := FromTar(bytes.NewReader(gzipTar(t, hs, bodies))); err != nil || tree.Digest != folder.Digest {
		t.Fatalf("%v %v", err, tree.Digest)
	}
}

func TestATarThatIsNotAPlainTreeIsRefused(t *testing.T) {
	base := func() ([]*tar.Header, []string) {
		var hs []*tar.Header
		var bodies []string
		for _, name := range []string{"extension.json", "hooks/up", "hooks/down"} {
			hs, bodies = append(hs, &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}), append(bodies, hello()[name])
		}
		return hs, bodies
	}
	with := func(h *tar.Header, body string) []byte {
		hs, bodies := base()
		return gzipTar(t, append(hs, h), append(bodies, body))
	}
	cases := []struct {
		name, want string
		data       []byte
	}{
		{"a link", "hooks/evil, which is a symbolic link", with(&tar.Header{Typeflag: tar.TypeSymlink, Name: "hooks/evil", Linkname: "/etc/shadow"}, "")},
		{"a hard link", "hooks/evil is not a plain file", with(&tar.Header{Typeflag: tar.TypeLink, Name: "hooks/evil", Linkname: "hooks/up"}, "")},
		{"a device", "dev is not a plain file", with(&tar.Header{Typeflag: tar.TypeChar, Name: "dev"}, "")},
		{"..", "leaves the tree", with(&tar.Header{Typeflag: tar.TypeReg, Name: "../evil"}, "x")},
		{"absolute", "an absolute path", with(&tar.Header{Typeflag: tar.TypeReg, Name: "/etc/evil"}, "x")},
		{"a file over 4 MiB", "big is larger than 4 MiB", with(&tar.Header{Typeflag: tar.TypeReg, Name: "big"}, string(make([]byte, MaxFile+1)))},
		{"a name twice", "two entries named hooks/up", with(&tar.Header{Typeflag: tar.TypeReg, Name: "hooks/up"}, "x")},
		{"not gzip", "not a gzip tar", []byte("hello")},
		{"nothing", "nothing was sent", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := FromTar(bytes.NewReader(c.data))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
}

func TestWriteGivesTheBoxsModesAndWritesNothingThroughALink(t *testing.T) {
	files := hello()
	files["extension.json"] = `{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d",
		"data": {"dirs": ["/var/lib/hello"], "backup": "data/backup", "restore": "data/restore"}}`
	files["data/backup"], files["data/restore"] = "#!/bin/sh\n", "#!/bin/sh\n"
	tree, err := FromDir(context.Background(), osSession(), writeDir(t, files))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(tree.Files["extension.json"], "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "staged")
	if err := Write(sys.OSFS{NoSync: true}, dir, tree, m.Executables()); err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, _ error) error {
		info, _ := d.Info()
		rel, _ := filepath.Rel(dir, p)
		modes[filepath.ToSlash(rel)] = info.Mode()
		return nil
	})
	want := map[string]os.FileMode{".": fs.ModeDir | 0o755, "hooks": fs.ModeDir | 0o755, "data": fs.ModeDir | 0o755,
		"extension.json": 0o644, "README.md": 0o644, "hooks/up": 0o644, "hooks/down": 0o644, "data/backup": 0o755, "data/restore": 0o755}
	if fmt.Sprint(modes) != fmt.Sprint(want) {
		t.Fatalf("modes %v, want %v", modes, want)
	}
	if again, err := ext.TreeDigest(sys.OSFS{}, dir); err != nil || again != tree.Digest {
		t.Fatalf("the written tree digests to %s (%v), not %s", again, err, tree.Digest)
	}
	if err := Write(sys.OSFS{NoSync: true}, dir, tree, nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a second write over the same folder: %v", err)
	}
	linked := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), linked); err != nil {
		t.Fatal(err)
	}
	if err := Write(sys.OSFS{NoSync: true}, filepath.Join(linked, "staged"), tree, nil); err == nil || !strings.Contains(err.Error(), "a link") {
		t.Fatalf("a write below a link: %v", err)
	}
}
