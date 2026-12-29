package exttree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A repository of examples, one folder each: --path names the extension's folder.
func examplesRepo(t *testing.T) string {
	t.Helper()
	files := map[string]string{"README.md": "examples\n"}
	for name, body := range hello() {
		files["hello-world/"+name] = body
	}
	repo := writeDir(t, files)
	outside := writeDir(t, hello())
	if err := os.Symlink(outside, filepath.Join(repo, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("hello-world", filepath.Join(repo, "alias")); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "examples")
	return repo
}

func TestACloneReadsTheFolderItsPathNames(t *testing.T) {
	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	repo := examplesRepo(t)
	src, err := ParseGit("file://" + repo + "@main")
	if err != nil {
		t.Fatal(err)
	}
	src.Path = "hello-world"
	tree, _, err := Clone(context.Background(), osSession(), src, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if string(tree.Files["hooks/up"]) != hello()["hooks/up"] || string(tree.Files["README.md"]) != hello()["README.md"] {
		t.Fatalf("the tree is not the subfolder's: %v", tree.Files)
	}
	for _, c := range []struct{ path, want string }{
		{"out", "symbolic link"},
		{"alias", "symbolic link"},
		{"nothing", "no folder nothing"},
		{"README.md", "not a folder"},
	} {
		src.Path = c.path
		if _, _, err := Clone(context.Background(), osSession(), src, t.TempDir()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--path %s: want %q, got %v", c.path, c.want, err)
		}
	}
}

func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"../x", "`..`"},
		{"a/../../x", "`..`"},
		{"..", "`..`"},
		{"/etc", "absolute"},
		{"a//b", "empty part"},
		{"./a", "a `.`"},
		{".git", "leaves out"},
		{"a\\b", "backslash"},
		{"", "empty"},
	} {
		if err := CheckPath(c.path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: want %q, got %v", c.path, c.want, err)
		}
	}
	for _, ok := range []string{"hello-world", "examples/hello", "hello-world/"} {
		if err := CheckPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}
