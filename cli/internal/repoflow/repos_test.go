package repoflow_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/repoflow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Added then removed as the admin: the file holds it, then not, and its lock is free after each.
func TestARepoIsAddedAndRemovedUnderTheAdminFilesLock(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	home := filepath.Join(root, "home", "tester")
	file := filepath.Join(home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(string(data), "<ROOT>", root)), 0o600); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_ADMIN_USER": "tester"})
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	e := &h.Env.Env
	ctx := context.Background()

	lockFree := func(when string) {
		t.Helper()
		lock, held, err := sys.TryLock(filepath.Join(home, ".abox", ".locks", "config.lock"))
		if err != nil || !held {
			t.Fatalf("%s: the admin file's lock is still held (%v)", when, err)
		}
		lock.Release()
	}
	holds := func() bool {
		t.Helper()
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(got), `"pin/me"`)
	}

	if holds() {
		t.Fatal("the fixture already holds pin/me")
	}
	added, err := repoflow.AddRepo(ctx, e, "pin/me", &repoflow.AddRequest{})
	if err != nil {
		t.Fatalf("add: %v (stderr %q)", err, h.Err.String())
	}
	if added.Slug != "pin/me" || added.Base != "main" || added.Probed {
		t.Errorf("added = %+v", added)
	}
	if !holds() {
		t.Error("after add, the admin's file does not hold pin/me")
	}
	lockFree("after add")

	if _, err := removeRepo(ctx, e, "pin/me"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if holds() {
		t.Error("after remove, the admin's file still holds pin/me")
	}
	lockFree("after remove")
}
