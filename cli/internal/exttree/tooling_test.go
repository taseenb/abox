package exttree

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// The author's tooling ext init writes never ships: a folder, a checkout, a zip, a client's tar and a git ref all leave
// the same files out, so each gives the folder's digest without them; package.json and README.md ship.
func TestTheAuthorsToolingIsLeftOutOfEveryWayATreeComesIn(t *testing.T) {
	tooling := map[string]string{
		"extension.schema.json": `{"$schema": "x"}`, "abox-ext.d.ts": "export {};\n", "tsconfig.json": "{}\n",
		"test/host.test.ts": "test\n", "test/fixtures/a.json": "{}\n",
		"contracts/repo-host@1/fake.ts": "fake\n", "contracts/repo-host@1/check.ts": "check\n",
	}
	shipped := hello()
	shipped["package.json"] = `{"type": "module"}`
	shipped["contracts/lib/listen.ts"] = "listen\n"
	shipped["contracts/repo-host@1/contract.json"] = "{}\n"
	shipped["services/test/x.ts"] = "deeper test/ ships\n"
	shipped["services/tsconfig.json"] = "{}\n"
	all := map[string]string{}
	var toolingBytes int64
	for name, body := range shipped {
		all[name] = body
	}
	for name, body := range tooling {
		all[name] = body
		toolingBytes += int64(len(body))
	}
	alone, err := FromDir(context.Background(), osSession(), writeDir(t, shipped))
	if err != nil {
		t.Fatal(err)
	}
	check := func(how string, tree Tree, err error) {
		t.Helper()
		switch {
		case err != nil:
			t.Fatalf("%s: %v", how, err)
		case tree.Digest != alone.Digest || len(tree.Files) != len(shipped) || tree.Bytes != alone.Bytes:
			t.Fatalf("%s: %v, %s; without the tooling %s", how, keys(tree.Files), tree.Digest, alone.Digest)
		case tree.LeftOut.Files != len(tooling) || tree.LeftOut.Bytes != toolingBytes ||
			strings.Join(tree.LeftOut.Names, " ") != "abox-ext.d.ts contracts/repo-host@1/check.ts contracts/repo-host@1/fake.ts extension.schema.json test/ tsconfig.json":
			t.Fatalf("%s: left out %+v, want %d files, %d bytes and their names", how, tree.LeftOut, len(tooling), toolingBytes)
		}
	}
	dir := writeDir(t, all)
	tree, err := FromDir(context.Background(), osSession(), dir)
	check("a folder", tree, err)

	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "v1")
	tree, err = FromDir(context.Background(), osSession(), dir)
	check("a checkout", tree, err)

	allowFileURLs = true
	defer func() { allowFileURLs = false }()
	src, err := ParseGit("file://" + dir + "@main")
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err = Clone(context.Background(), osSession(), src, t.TempDir())
	check("a git ref", tree, err)

	var entries []zipEntry
	for name, body := range all {
		entries = append(entries, zipEntry{name: "abox-hello-main/" + name, body: body})
	}
	tree, err = FromZip(sys.OSFS{}, writeZip(t, entries))
	check("a zip", tree, err)

	files := map[string][]byte{}
	for name, body := range all {
		files[name] = []byte(body)
	}
	tree, err = FromTar(bytes.NewReader(Pack(Tree{Files: files})))
	check("a client's tar", tree, err)
}
