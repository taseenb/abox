package extflow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
)

func stageBox(t *testing.T) (root string, e Env) {
	t.Helper()
	root = clitest.MakeBox(t, t.TempDir())
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "home", "tester", ".abox", "config.json"), strings.ReplaceAll(string(data), "<ROOT>", root))
	writeFile(t, filepath.Join(root, "etc", "abox", "instance.json"), `{"schema":"abox/instance@1","schema_version":1,"extensions":{}}`+"\n")
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "ABOX_ADMIN_USER": "tester", "ABOX_SRC": repo})
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + filepath.Join(root, "home", "tester") + ":/bin/bash\n")
	h.Runner.On("getent", "group", "1000").Prints("tester:x:1000:\n")
	e, err = NewEnv(context.Background(), h.Env.Session, true)
	if err != nil {
		t.Fatal(err)
	}
	return root, e
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func helloCopy(t *testing.T, readme string) string {
	t.Helper()
	from, err := filepath.Abs(filepath.Join("..", "..", "testdata", "outside", "outside-hello"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "outside-hello")
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	if readme != "" {
		writeFile(t, filepath.Join(dir, "README.md"), readme)
	}
	return dir
}

func stage(t *testing.T, e Env, from string) *Consent {
	t.Helper()
	c, err := Stage(context.Background(), e, StageRequest{From: from})
	if err != nil || !c.OK || c.Staged == "" {
		t.Fatalf("stage %s: %+v %v", from, c, err)
	}
	return c
}

func TestAStagedTreeIsInstalledAsTheIDItNamesAndTheCatalogReadAgainHasIt(t *testing.T) {
	root, e := stageBox(t)
	c := stage(t, e, helloCopy(t, ""))
	other := stage(t, e, helloCopy(t, "another tree\n")) // staged before the install: a stage refuses an id the catalog has
	catalog := filepath.Join(root, "var", "lib", "abox", "extensions")
	in, err := InstallStaged(context.Background(), e, "outside-hello", c.Staged)
	if err != nil {
		t.Fatal(err)
	}
	if in.Manifest == nil || in.Manifest.ID != "outside-hello" || in.View.Cat["outside-hello"] != in.Manifest {
		t.Fatalf("the catalog read again: %+v", in)
	}
	if in.Source.Digest != c.Digest || in.Source.AddedAt != clitest.Now.Format(time.RFC3339) || in.Source.AddedBy == "" {
		t.Errorf("the source recorded: %+v", in.Source)
	}
	if _, err := os.Stat(filepath.Join(catalog, "outside-hello", ext.OutsideTree, ext.ManifestFile)); err != nil {
		t.Errorf("the tree is not in the catalog: %v", err)
	}
	if _, err := os.Stat(filepath.Join(catalog, ext.StagedDir, c.Staged)); !os.IsNotExist(err) {
		t.Errorf("the staged tree is still staged: %v", err)
	}
	if err := in.PutBack(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(catalog, "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("the undo left the tree in the catalog: %v", err)
	}
	if _, err := InstallStaged(context.Background(), e, "outside-hello", c.Staged); err != nil {
		t.Errorf("the tree put back is the staged one: %v", err)
	}
	if _, err := InstallStaged(context.Background(), e, "outside-hello", other.Staged); err == nil ||
		!strings.Contains(err.Error(), "the outside catalog already has outside-hello") {
		t.Errorf("a second tree of an id the catalog has: %v", err)
	}
	if _, err := os.Stat(filepath.Join(catalog, ext.StagedDir, other.Staged)); err != nil {
		t.Errorf("the second tree left the staged trees: %v", err)
	}
}

func TestAStagedTreeChangedSinceItsStageOrOfAnotherIDIsNotInstalled(t *testing.T) {
	root, e := stageBox(t)
	c := stage(t, e, helloCopy(t, ""))
	catalog := filepath.Join(root, "var", "lib", "abox", "extensions")
	if _, err := InstallStaged(context.Background(), e, "docker", c.Staged); err == nil ||
		!strings.Contains(err.Error(), "is the extension outside-hello, not docker") {
		t.Errorf("another id: %v", err)
	}
	writeFile(t, filepath.Join(catalog, ext.StagedDir, c.Staged, ext.OutsideTree, "hooks", "up"), "#!/bin/sh\necho changed after the consent\n")
	if _, err := InstallStaged(context.Background(), e, "outside-hello", c.Staged); err == nil ||
		!strings.Contains(err.Error(), "the staged tree "+c.Staged+" changed after it was staged") {
		t.Errorf("a changed tree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(catalog, "outside-hello")); !os.IsNotExist(err) {
		t.Errorf("in the catalog: %v", err)
	}
}

func TestAStagedTreePrunedAfterAnHourIsStagedAgainNotInstalled(t *testing.T) {
	root, e := stageBox(t)
	c := stage(t, e, helloCopy(t, ""))
	entry := filepath.Join(filepath.Join(root, "var", "lib", "abox", "extensions"), ext.StagedDir, c.Staged)
	at := clitest.Now.Add(-61 * time.Minute)
	if err := os.Chtimes(entry, at, at); err != nil {
		t.Fatal(err)
	}
	stage(t, e, helloCopy(t, "another tree\n")) // a stage prunes what waited more than StagedFor
	if _, err := InstallStaged(context.Background(), e, "outside-hello", c.Staged); err == nil ||
		!strings.Contains(err.Error(), "no staged tree "+c.Staged+". A staged tree is kept for 1h0m0s, so stage it again") {
		t.Errorf("a pruned tree: %v", err)
	}
}
