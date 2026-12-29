package ext

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

func filesTree() map[string][]byte {
	return map[string][]byte{"extension.json": []byte("{}"), "hooks/up": []byte("up"), "opencode/skills/s/SKILL.md": []byte("skill"), "README.md": nil}
}

func TestAFilesReaderReadsATreeHeldInMemoryAsTheDiskWould(t *testing.T) {
	root := filepath.Join(t.TempDir(), "x")
	r := FilesReader(root, filesTree())
	if data, err := r.ReadFile(filepath.Join(root, "hooks", "up")); err != nil || string(data) != "up" {
		t.Fatalf("%q %v", data, err)
	}
	if _, err := r.ReadFile(filepath.Join(root, "hooks")); err == nil {
		t.Fatal("a folder is not a file")
	}
	if info, err := r.Lstat(filepath.Join(root, "opencode", "skills")); err != nil || !info.IsDir() {
		t.Fatalf("%v %v", info, err)
	}
	if info, err := r.Lstat(filepath.Join(root, "README.md")); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("%v %v", info, err)
	}
	if _, err := r.Lstat(filepath.Join(root, "nope")); err == nil {
		t.Fatal("a missing file")
	}
	entries, err := r.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, fmt.Sprintf("%s:%v", e.Name(), e.IsDir()))
	}
	if fmt.Sprint(names) != "[README.md:false extension.json:false hooks:true opencode:true]" {
		t.Fatal(names)
	}
	tree, err := r.ReadTree(filepath.Join(root, "opencode"), sys.TreeLimits{Entries: 10, Bytes: 100})
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, e := range tree {
		names = append(names, fmt.Sprintf("%s:%s", e.Name, e.Data))
	}
	if fmt.Sprint(names) != "[skills: skills/s: skills/s/SKILL.md:skill]" {
		t.Fatal(names)
	}
	if _, err := r.ReadTree(root, sys.TreeLimits{Entries: 3, Bytes: 100}); err != sys.ErrTreeLimit {
		t.Fatalf("limits: %v", err)
	}
	if digest, err := TreeDigest(r, root); err != nil || digest != DigestFiles(filesTree()) {
		t.Fatalf("%s %v", digest, err)
	}
}
