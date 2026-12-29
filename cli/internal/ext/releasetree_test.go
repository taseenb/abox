package ext

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const repoRoot = "../../.."

// archiveFiles: the regular files of `git archive --format=tar` (the release tree, scripts/release.sh) and their bytes.
func archiveFiles(t *testing.T, data []byte) map[string][]byte {
	files, _ := archiveEntries(t, data)
	return files
}

// archiveEntries: archiveFiles, and the folders the archive writes (each name without its trailing slash). A folder
// whose files are all left out is still written, empty, unless .gitattributes leaves the folder itself out.
func archiveEntries(t *testing.T, data []byte) (map[string][]byte, map[string]bool) {
	t.Helper()
	files, dirs := map[string][]byte{}, map[string]bool{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, dirs
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeDir {
			dirs[strings.TrimSuffix(h.Name, "/")] = true
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue // the pax header git archive writes (the commit id)
		}
		if files[h.Name], err = io.ReadAll(tr); err != nil {
			t.Fatal(err)
		}
	}
}

// extensionFile splits extensions/ID/REL; ok is false outside an extension's tree.
func extensionFile(name string) (id, rel string, ok bool) {
	rest, ok := strings.CutPrefix(name, "extensions/")
	if !ok {
		return "", "", false
	}
	id, rel, ok = strings.Cut(rest, "/")
	return id, rel, ok
}

// The release tree is `git archive` of HEAD, and .gitattributes's export-ignore lines leave the author's tooling out
// of each extensions/ID/: the same set ext.AuthorTooling leaves out of an outside tree. The fixture holds every name
// of that set (the root files from toolingFiles itself, so a new one fails here until .gitattributes has it) and the
// near misses that do ship.
func TestTheReleaseTreeLeavesOutTheAuthorsTooling(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	attrs, err := os.ReadFile(filepath.Join(repoRoot, ".gitattributes"))
	if err != nil {
		t.Fatal(err)
	}
	rels := []string{ToolingTestDir + "/a.test.ts", ToolingTestDir + "/sub/b.ts", "contracts/repo-host@1/fake.ts",
		"contracts/repo-host@1/check.ts", "contracts/lib/fake.ts",
		// shipped
		"extension.json", "main.ts", "package.json", "README.md", "test.ts", "src/test/c.ts", "src/tsconfig.json",
		"web/fake.ts", "contracts/repo-host@1/contract.json", "contracts/repo-host@1/types.ts",
		"contracts/lib/listen.ts", "contracts/fake.ts"}
	for name := range toolingFiles {
		rels = append(rels, name, "src/"+name)
	}
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitattributes", attrs)
	for _, rel := range rels {
		write("extensions/demo/"+rel, []byte(rel+"\n"))
	}
	// the examples (examples/NAME) are the authors' to copy, never the release's
	write("examples/demo/extension.json", []byte("{}\n"))
	// nor are the developers' docs (docs/)
	write("docs/security.md", []byte("# security\n"))
	// nor is the brand's source (brand/): the box reads only what it generates
	write("brand/tokens.json", []byte("{}\n"))
	write("brand/marks/source.svg", []byte("<svg/>\n"))
	// but the README's images are (brand/marks/gen/'s wordmark): the README and every image it names
	readme, err := os.ReadFile(filepath.Join(repoRoot, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	write("README.md", readme)
	images := readmeImages(string(readme))
	if len(images) == 0 {
		t.Fatal("the README names no image")
	}
	for _, rel := range images {
		data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("the README's image %s: %v", rel, err)
		}
		write(rel, data)
	}
	// nor is the record of the first-party icons' sources and terms
	write("extensions/ICONS.md", []byte("# icons\n"))
	// nor is the website (website/): scripts/site.sh publishes it
	write("website/package.json", []byte("{}\n"))
	// the rule is the extensions' only: the repository's own test/ and tsconfig.json are not under it
	write("test/x.ts", []byte("x\n"))
	write("tsconfig.json", []byte("{}\n"))
	git := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	git("init", "-q")
	git("add", "-A")
	tree := strings.TrimSpace(string(git("write-tree")))
	files, dirs := archiveEntries(t, git("archive", "--format=tar", tree))
	if dirs["extensions/demo/"+ToolingTestDir] {
		t.Errorf("extensions/demo/%s/ is in the release tree, empty: .gitattributes must leave the folder itself out", ToolingTestDir)
	}
	if !dirs["extensions/demo/src/"+ToolingTestDir] {
		t.Errorf("extensions/demo/src/%s/ left out: only an extension's top %s/ is its tests", ToolingTestDir, ToolingTestDir)
	}
	for _, rel := range rels {
		_, shipped := files["extensions/demo/"+rel]
		if want := !AuthorTooling(rel); shipped != want {
			t.Errorf("extensions/demo/%s: shipped %v, want %v (ext.AuthorTooling and .gitattributes disagree)", rel, shipped, want)
		}
	}
	if _, ok := files["examples/demo/extension.json"]; ok || dirs["examples"] || dirs["examples/demo"] {
		t.Error("examples/ is in the release tree: .gitattributes must leave it out (/examples export-ignore)")
	}
	if _, ok := files["docs/security.md"]; ok || dirs["docs"] {
		t.Error("docs/ is in the release tree: .gitattributes must leave it out (/docs export-ignore)")
	}
	for _, rel := range []string{"brand/tokens.json", "brand/marks/source.svg"} {
		if _, ok := files[rel]; ok {
			t.Errorf("%s is in the release tree: .gitattributes must leave the brand's source out (/brand/** export-ignore)", rel)
		}
	}
	for _, rel := range images {
		if _, ok := files[rel]; !ok {
			t.Errorf("the README's image %s is not in the release tree: .gitattributes must keep brand/marks/gen/", rel)
		}
	}
	if _, ok := files["extensions/ICONS.md"]; ok {
		t.Error("extensions/ICONS.md is in the release tree: .gitattributes must leave it out (/extensions/ICONS.md export-ignore)")
	}
	if _, ok := files["website/package.json"]; ok || dirs["website"] {
		t.Error("website/ is in the release tree: .gitattributes must leave it out (/website export-ignore)")
	}
	for _, name := range []string{"test/x.ts", "tsconfig.json"} {
		if _, ok := files[name]; !ok {
			t.Errorf("%s left out: the export-ignore lines reach past extensions/*/", name)
		}
	}
}

// readmeImages: the repository's own paths the README's images name (src, srcset, markdown), not a URL.
func readmeImages(text string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?:src|srcset)="([^"]+)"|!\[[^\]]*\]\(([^)\s]+)`).FindAllStringSubmatch(text, -1) {
		if rel := m[1] + m[2]; !strings.Contains(rel, "://") && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

// HEAD's release tree holds no tooling under extensions/, and a box's digest of each shipped extension (TreeDigest of
// what the archive unpacks) is the one TestFirstPartyDigests records.
func TestTheReleaseTreeOfHEADShipsNoToolingAndTheRecordedDigests(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	if top, err := exec.Command("git", "-C", root, "rev-parse", "--show-toplevel").Output(); err != nil ||
		filepath.Clean(strings.TrimSpace(string(top))) != filepath.Clean(evalLinks(root)) {
		t.Skipf("%s is not a git checkout (%v)", root, err)
	}
	data, err := exec.Command("git", "-C", root, "archive", "--format=tar", "HEAD", "extensions").Output()
	if err != nil {
		t.Fatalf("git archive: %v", err)
	}
	files, dirs := archiveEntries(t, data)
	// git archive HEAD reads HEAD's .gitattributes: an edited one is checked once committed (the fixture test holds it)
	if dirty, err := exec.Command("git", "-C", root, "status", "--porcelain", "--", ".gitattributes").Output(); err != nil ||
		len(dirty) > 0 {
		t.Logf(".gitattributes is edited since HEAD: the release tree's folders are checked once committed")
		dirs = nil
	}
	for dir := range dirs {
		if _, rel, ok := extensionFile(dir); ok && rel == ToolingTestDir {
			t.Errorf("the release tree ships the empty folder %s/ (.gitattributes leaves its files out, not the folder)", dir)
		}
	}
	byID := map[string]map[string][]byte{}
	for name, content := range files {
		id, rel, ok := extensionFile(name)
		if !ok {
			continue
		}
		if AuthorTooling(rel) {
			t.Errorf("the release tree ships %s, the author's tooling (.gitattributes leaves it out)", name)
		}
		if byID[id] == nil {
			byID[id] = map[string][]byte{}
		}
		byID[id][rel] = content
	}
	recorded, err := os.ReadFile(filepath.Join(repoRoot, "cli/testdata/ext-digests.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	if err := json.Unmarshal(recorded, &want); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		// an extension edited since HEAD is checked once committed (TestFirstPartyDigests holds the working tree)
		if dirty, err := exec.Command("git", "-C", root, "status", "--porcelain", "--", "extensions/"+id,
			"cli/testdata/ext-digests.json").Output(); err != nil || len(dirty) > 0 {
			t.Logf("extensions/%s is edited since HEAD: its shipped digest is checked once committed", id)
			continue
		}
		if got := DigestFiles(byID[id]); got != want[id] {
			t.Errorf("the box's digest of the shipped extensions/%s is %s, the recorded one %s", id, got, want[id])
		}
	}
}

func evalLinks(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}
