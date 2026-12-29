package exttree

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFolderNearItsLimitKeepsEveryFileBesideItsDotFiles(t *testing.T) {
	dir := writeDir(t, hello())
	payload := filepath.Join(dir, "payload")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		if err := os.WriteFile(filepath.Join(payload, fmt.Sprintf(".cache%02d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 994; i++ {
		if err := os.WriteFile(filepath.Join(payload, fmt.Sprintf("f%03d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := FromDir(context.Background(), osSession(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Files) != 4+994 {
		t.Fatalf("%d files read, want %d", len(tree.Files), 4+994)
	}
	if err := os.WriteFile(filepath.Join(payload, "f994"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FromDir(context.Background(), osSession(), dir); err == nil || !strings.Contains(err.Error(), "more than 1000 files") {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestAFolderRefusesTheNamesAnArchiveRefuses(t *testing.T) {
	for _, name := range []string{`lib\setup`, "lib/set\tup"} {
		files := hello()
		files[name] = "#!/bin/sh\n"
		_, err := FromDir(context.Background(), osSession(), writeDir(t, files))
		if want := nameProblem(name); err == nil || !strings.HasSuffix(err.Error(), ": "+want) {
			t.Errorf("%q: %v, want %q", name, err, want)
		}
		packed := gzipTar(t, []*tar.Header{{Typeflag: tar.TypeReg, Name: "extension.json", Mode: 0o644}, {Typeflag: tar.TypeReg, Name: name, Mode: 0o644}},
			[]string{manifest, "#!/bin/sh\n"})
		if _, err := FromTar(bytes.NewReader(packed)); err == nil || !strings.Contains(err.Error(), nameProblem(name)) {
			t.Errorf("%q sent: %v", name, err)
		}
	}
}

func TestAnArchiveWithAFileAndAFolderOfOneNameIsRefusedByName(t *testing.T) {
	zipped := writeZip(t, append(helloZip("hello-main/"), zipEntry{name: "hello-main/skills/x", body: "a file"},
		zipEntry{name: "hello-main/skills/x/SKILL.md", body: "a skill"}))
	if _, err := FromZip(osSession().FS, zipped); err == nil || !strings.HasSuffix(err.Error(), ": skills/x is a file and a folder") {
		t.Errorf("zip: %v", err)
	}
	packed := gzipTar(t, []*tar.Header{{Typeflag: tar.TypeReg, Name: "extension.json", Mode: 0o644}, {Typeflag: tar.TypeReg, Name: "skills/x", Mode: 0o644},
		{Typeflag: tar.TypeReg, Name: "skills/x/SKILL.md", Mode: 0o644}}, []string{manifest, "a file", "a skill"})
	if _, err := FromTar(bytes.NewReader(packed)); err == nil || err.Error() != "the extension sent: skills/x is a file and a folder" {
		t.Errorf("tar: %v", err)
	}
}
