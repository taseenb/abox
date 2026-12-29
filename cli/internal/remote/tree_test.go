package remote

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// writeTree: a release's tree with its binary for an amd64 box; bareTree: the same with none.
func writeTree(t *testing.T, version string, more map[string]string) string {
	t.Helper()
	files := map[string]string{TreeBinary(version, ArchAmd64): string(elfAmd64)}
	for k, v := range more {
		files[k] = v
	}
	return bareTree(t, version, files)
}

func bareTree(t *testing.T, version string, more map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"install.sh": "#!/bin/bash\necho \"installer ran: $*\"\n", "lib/install.sh": "#!/bin/bash\necho install\n", "bin/abox": "#!/bin/bash\necho abox\n", "VERSION": version + "\n", "README.md": "readme\n", "web/dist/index.html": "ui\n"}
	for k, v := range more {
		files[k] = v
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") || name == "bin/abox" {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type entry struct {
	mode int64
	body string
}

func unpack(t *testing.T, data []byte) (names []string, byName map[string]entry) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	byName = map[string]entry{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		names = append(names, h.Name)
		byName[h.Name] = entry{h.Mode, string(body)}
		if h.Typeflag != tar.TypeReg || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Fatalf("%s: only plain files, owned by nobody in particular: %+v", h.Name, h)
		}
	}
	return names, byName
}

func osSession() sys.Session {
	return sys.Session{FS: sys.OSFS{NoSync: true}, Runner: sys.OSRunner{}, Getenv: os.Getenv}
}

func TestAPlainTreeIsPackedWholeAndTheSameEveryTime(t *testing.T) {
	dir := writeTree(t, "1.2.3", map[string]string{"prompts/triage.md": "triage\n", "web/dist/assets/app.js": "js\n", ".DS_Store": "junk"})
	a, err := PackSource(context.Background(), osSession(), dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	b, err := PackSource(context.Background(), osSession(), dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, b.Data) {
		t.Fatal("the same tree must pack to the same bytes")
	}
	if a.Version != "1.2.3" || a.Files != 9 {
		t.Fatalf("%+v", a)
	}
	names, by := unpack(t, a.Data)
	if !sort.StringsAreSorted(names) {
		t.Fatalf("names must be in order: %v", names)
	}
	for _, n := range names {
		if strings.HasPrefix(n, "/") || strings.Contains(n, "..") || strings.HasSuffix(n, ".DS_Store") {
			t.Fatalf("unusable name %q", n)
		}
	}
	if by["lib/install.sh"].mode != 0o755 || by["bin/abox"].mode != 0o755 || by["README.md"].mode != 0o644 || by["web/dist/assets/app.js"].mode != 0o644 {
		t.Fatalf("modes: %v", by)
	}
	if by["VERSION"].body != "1.2.3\n" || by["prompts/triage.md"].body != "triage\n" {
		t.Fatalf("contents: %v", by)
	}
}

func TestATreeThatIsNotAReleaseIsRefusedWithTheReason(t *testing.T) {
	cases := map[string]struct {
		build func(t *testing.T) string
		want  string
	}{
		"no installer": {func(t *testing.T) string {
			d := writeTree(t, "1.2.3", nil)
			_ = os.Remove(filepath.Join(d, "lib", "install.sh"))
			return d
		}, "lib/install.sh"},
		"no root installer (the entry the client runs)": {func(t *testing.T) string {
			d := writeTree(t, "1.2.3", nil)
			_ = os.Remove(filepath.Join(d, "install.sh"))
			return d
		}, "install.sh"},
		"no built web UI": {func(t *testing.T) string {
			d := writeTree(t, "1.2.3", nil)
			_ = os.Remove(filepath.Join(d, "web", "dist", "index.html"))
			return d
		}, "has no built web UI. Run bash scripts/build.sh in it first"},
		"no CLI": {func(t *testing.T) string {
			d := writeTree(t, "1.2.3", nil)
			_ = os.Remove(filepath.Join(d, "bin", "abox"))
			return d
		}, "bin/abox"},
		"no version": {func(t *testing.T) string {
			d := writeTree(t, "1.2.3", nil)
			_ = os.Remove(filepath.Join(d, "VERSION"))
			return d
		}, "VERSION"},
		"a version that is not one": {func(t *testing.T) string { return writeTree(t, "1.2.3; rm -rf /", nil) }, "VERSION"},
		"an empty version":          {func(t *testing.T) string { return writeTree(t, "", nil) }, "VERSION"},
		"a file":                    {func(t *testing.T) string { return filepath.Join(writeTree(t, "1.2.3", nil), "VERSION") }, "not a directory"},
		"nothing there":             {func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }, "absent"},
	}
	for name, c := range cases {
		if _, err := PackSource(context.Background(), osSession(), c.build(t), ArchAmd64); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error that says %q, got %v", name, c.want, err)
		}
	}
}

func TestASymbolicLinkInATreeIsRefused(t *testing.T) {
	dir := writeTree(t, "1.2.3", nil)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "lib", "passwd")); err != nil {
		t.Skip(err)
	}
	if _, err := PackSource(context.Background(), osSession(), dir, ArchAmd64); err == nil || !strings.Contains(err.Error(), "symbolic link") || !strings.Contains(err.Error(), "lib/passwd") {
		t.Fatalf("%v", err)
	}
}

func TestATreeHasLimits(t *testing.T) {
	dir := writeTree(t, "1.2.3", map[string]string{"a": "1", "b": "2", "c": "3"})
	defer func(n int, b int64) { maxTreeEntries, maxTreeBytes = n, b }(maxTreeEntries, maxTreeBytes)
	maxTreeEntries = 5
	if _, err := PackSource(context.Background(), osSession(), dir, ArchAmd64); err == nil || !strings.Contains(err.Error(), "more than 5 files") {
		t.Fatalf("%v", err)
	}
	maxTreeEntries, maxTreeBytes = 1000, 30
	if _, err := PackSource(context.Background(), osSession(), dir, ArchAmd64); err == nil || !strings.Contains(err.Error(), "more than 30 bytes") {
		t.Fatalf("%v", err)
	}
}

func hasGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
}

// A checkout is packed as git sees it, with the built web UI, which git ignores; never .git, node_modules or other output.
func TestAGitCheckoutIsPackedAsGitSeesIt(t *testing.T) {
	hasGit(t)
	dir := writeTree(t, "1.2.3-dev", map[string]string{
		"runner/package.json": "{}\n", "node_modules/x/index.js": "ignored", "dist/abox_1.2.3": "ignored", "web/dist/index.html": "ui\n", "gone.txt": "deleted later\n",
		".gitignore": "node_modules/\ndist/\n", "web/dist/assets/app.js": "js\n",
	})
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("add", "-A")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil { // tracked, deleted since: not on disk, so not sent
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "install.sh"), []byte("#!/bin/bash\necho changed after add\n"), 0o755); err != nil { // the work in front of the person
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new-file.txt"), []byte("untracked\n"), 0o644); err != nil { // untracked, not ignored
		t.Fatal(err)
	}
	tree, err := PackSource(context.Background(), osSession(), dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	names, by := unpack(t, tree.Data)
	for _, n := range names {
		if strings.HasPrefix(n, ".git/") || strings.HasPrefix(n, "node_modules") || n == "dist/abox_1.2.3" || n == "gone.txt" {
			t.Errorf("%s must not be sent", n)
		}
	}
	for _, n := range []string{"runner/package.json", "web/dist/index.html", "web/dist/assets/app.js", "new-file.txt", ".gitignore", "lib/install.sh", "VERSION"} {
		if _, ok := by[n]; !ok {
			t.Errorf("%s is missing from %v", n, names)
		}
	}
	if !strings.Contains(by["lib/install.sh"].body, "changed after add") {
		t.Fatalf("the file is sent as it is on disk: %q", by["lib/install.sh"].body)
	}
}

func TestGitIsAskedForTheFileListAndItsAnswerIsChecked(t *testing.T) {
	dir := writeTree(t, "1.2.3", map[string]string{"with space.txt": "a\n", "odd\nname.txt": "b\n", "sub/dir/file": "c\n"})
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	listing := func(names ...string) string { return strings.Join(names, "\x00") + "\x00" }
	good := listing("VERSION", "bin/abox", "lib/install.sh", "with space.txt", "odd\nname.txt", "sub/dir/file", "deleted-since.txt", "submodule")
	if err := os.Mkdir(filepath.Join(dir, "submodule"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &systest.FakeRunner{}
	fake.On("git").Prints(good)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fake, Getenv: func(string) string { return "" }}
	tree, err := PackSource(context.Background(), s, dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	want := "git -c core.fsmonitor=false -C " + dir + " ls-files -z --cached --others --exclude-standard"
	if got := fake.Calls(); len(got) != 1 || got[0] != want {
		t.Fatalf("got %v\nwant %s", got, want)
	}
	if got := fake.Recorded()[0].Cmd.Env; !slices.Equal(got, sys.GitNoFetch) {
		t.Fatalf("the listing may fetch: %v", got)
	}
	names, _ := unpack(t, tree.Data)
	if strings.Join(names, "|") != "VERSION|bin/abox|"+TreeBinary("1.2.3", ArchAmd64)+"|lib/install.sh|odd\nname.txt|sub/dir/file|web/dist/index.html|with space.txt" {
		t.Fatalf("a name with a newline or a space survives, a deleted file and a directory are skipped: %q", names)
	}
	for _, bad := range []string{"../outside", "/etc/passwd", "a/../../b", "./x", "a//b", "a/./b"} {
		fake := &systest.FakeRunner{}
		fake.On("git").Prints(listing("VERSION", "bin/abox", "lib/install.sh", bad))
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fake, Getenv: func(string) string { return "" }}
		if _, err := PackSource(context.Background(), s, dir, ArchAmd64); err == nil || !strings.Contains(err.Error(), "unusual path") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestACheckoutWithoutGitSaysSo(t *testing.T) {
	dir := writeTree(t, "1.2.3", nil)
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &systest.FakeRunner{}
	fake.On("git").Fails(sys.ErrNotFound)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: fake, Getenv: func(string) string { return "" }}
	if _, err := PackSource(context.Background(), s, dir, ArchAmd64); err == nil || !strings.Contains(err.Error(), "git") || !strings.Contains(err.Error(), "unpacked release") {
		t.Fatalf("%v", err)
	}
}

func TestThePackedTreeUnpacksWithTheSystemsTar(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("no tar")
	}
	dir := writeTree(t, "1.2.3", map[string]string{"a/very/" + strings.Repeat("long", 30) + "/name.txt": "long name\n"})
	tree, err := PackSource(context.Background(), osSession(), dir, ArchAmd64)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	cmd := exec.Command("tar", "-xzf", "-", "-C", out)
	cmd.Stdin = bytes.NewReader(tree.Data)
	if msg, err := cmd.CombinedOutput(); err != nil || len(msg) != 0 {
		t.Fatalf("tar: %v %q", err, msg)
	}
	for name, mode := range map[string]os.FileMode{"lib/install.sh": 0o755, "bin/abox": 0o755, "VERSION": 0o644} {
		info, err := os.Stat(filepath.Join(out, name))
		if err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
}

// A directory linked outside while git's index lists files inside it must not leak them (Lstat alone misses it).
func TestAFileReachedThroughASymbolicLinkedDirectoryIsNeverSent(t *testing.T) {
	hasGit(t)
	dir := writeTree(t, "1.2.3", map[string]string{"x/secret.txt": "tracked, in the tree\n", "x/deeper/also.txt": "x\n"})
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"secret.txt", "deeper/also.txt"} {
		if err := os.WriteFile(filepath.Join(outside, filepath.FromSlash(f)), []byte("OUTSIDE THE TREE\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("git", "-C", dir, "init", "-q")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	add := exec.Command("git", "-C", dir, "add", "-A")
	add.Env = cmd.Env
	if out, err := add.CombinedOutput(); err != nil {
		t.Skipf("git add: %v %s", err, out)
	}
	if err := os.RemoveAll(filepath.Join(dir, "x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "x")); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree, err := PackSource(context.Background(), osSession(), dir, ArchAmd64)
	if err == nil {
		_, by := unpack(t, tree.Data)
		t.Fatalf("a file outside the tree was packed: %q", by["x/secret.txt"].body)
	}
	if !strings.Contains(err.Error(), "symbolic link") || !strings.Contains(err.Error(), "x") {
		t.Fatalf("%v", err)
	}
}

func TestTheSourceDirectoryItselfMayBeALink(t *testing.T) {
	real := writeTree(t, "1.2.3", nil)
	link := filepath.Join(t.TempDir(), "abox")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if _, err := PackSource(context.Background(), osSession(), link, ArchAmd64); err != nil {
		t.Fatalf("%v", err)
	}
}

// The size limit (against a wrong --source with a disk image) fires from the file's size, before it is read.
type spyFS struct {
	sys.FS
	read []string
}

func (s *spyFS) ReadFile(path string) ([]byte, error) {
	s.read = append(s.read, filepath.Base(path))
	return s.FS.ReadFile(path)
}

func TestTheSizeLimitIsCheckedBeforeAFileIsRead(t *testing.T) {
	dir := writeTree(t, "1.2.3", map[string]string{"huge.bin": strings.Repeat("x", 5000)})
	defer func(n int, b int64) { maxTreeEntries, maxTreeBytes = n, b }(maxTreeEntries, maxTreeBytes)
	maxTreeBytes = 1000
	spy := &spyFS{FS: sys.OSFS{NoSync: true}}
	_, err := PackSource(context.Background(), sys.Session{FS: spy, Runner: sys.OSRunner{}, Getenv: os.Getenv}, dir, ArchAmd64)
	if err == nil || !strings.Contains(err.Error(), "more than 1000 bytes") {
		t.Fatalf("%v", err)
	}
	for _, name := range spy.read {
		if name == "huge.bin" {
			t.Fatalf("the oversized file was read into memory before the limit was applied (read: %v)", spy.read)
		}
	}
}

// A tree's catalog is extensions/ID/extension.json; nothing else counts.
func TestExtensionIDsReadTheCatalog(t *testing.T) {
	for _, tc := range []struct{ prefix, want string }{{"./extensions/", "docker,mise"}, {"./config/extensions/", ""}} {
		prefix := tc.prefix
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, name := range []string{"mise/extension.json", "docker/extension.json", "docker/files/daemon.json"} {
			if err := tw.WriteHeader(&tar.Header{Name: prefix + name, Mode: 0o644, Size: 3}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte("{}\n")); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(Tree{Data: buf.Bytes()}.ExtensionIDs(), ","); got != tc.want {
			t.Errorf("%s: %q", prefix, got)
		}
	}
}
