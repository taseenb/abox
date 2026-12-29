package repoflow_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

// a name the renames file shows renamed away is not taken
// again, by a new project or by a rename's target, except by the project going back to a name it had; the previews
// read the renames file.
func TestANameRenamedAwayIsNotTakenAgain(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	home := filepath.Join(root, "home", "tester")
	file := filepath.Join(home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "<ROOT>", root)
	text = strings.Replace(text, `"repos": []`, `"repos": [{"slug": "o/site", "base": "main"}, {"slug": "a/b", "base": "main"}]`, 1)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	h := clitest.New(map[string]string{"ABOX_ROOT": root, "ABOX_ADMIN_USER": "tester"})
	h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	e := &h.Env.Env
	ctx := context.Background()
	refused := func(err error, want string) {
		t.Helper()
		if err == nil || err.Error() != want {
			t.Fatalf("err %v, want %q", err, want)
		}
	}
	rename := func(name, next string, renames []box.ProjectRename) error {
		_, err := edited(ctx, e, func(doc any, file string) (bool, error) {
			return true, repoflow.WithProjectRenamed(doc, name, next, renames, map[string]string{"acme": "acme"}, file)
		})
		return err
	}

	if _, err := addProject(ctx, e, repoflow.NewProject{Name: "shop", Repos: []string{"o/site"}}); err != nil {
		t.Fatal(err)
	}
	if err := rename("shop", "store", nil); err != nil {
		t.Fatal(err)
	}
	renames := []box.ProjectRename{{From: "shop", To: "store"}}
	_, err = addProject(ctx, e, repoflow.NewProject{Name: "shop", Repos: []string{"a/b"}, Renames: renames})
	refused(err, "shop was renamed to store. Choose another name.")
	if _, err := addProject(ctx, e, repoflow.NewProject{Name: "blog", Repos: []string{"a/b"}, Renames: renames}); err != nil {
		t.Fatal(err)
	}
	refused(rename("blog", "shop", renames), "shop was renamed to store. Choose another name.")
	refused(rename("blog", "acme", renames), "acme is the command word of the extension acme (abox acme), so it cannot name a project. Choose another name; abox ext words lists the words.")
	if err := rename("store", "shop", renames); err != nil {
		t.Fatalf("store going back to shop: %v", err)
	}

	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(box.ProjectRenamesFile(p)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(box.ProjectRenamesFile(p), []byte(`{"renames": [{"from": "shop", "to": "store"}, {"from": "store", "to": "shop"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = repoflow.PreviewAddProject(ctx, e, repoflow.NewProject{Name: "store", Repos: []string{"o/site"}})
	refused(err, "store was renamed to shop. Choose another name.")
	_, err = repoflow.PreviewRenameProject(ctx, e, "blog", "store")
	refused(err, "store was renamed to shop. Choose another name.")
	if _, err := repoflow.PreviewRenameProject(ctx, e, "shop", "store"); err != nil {
		t.Errorf("shop going back to store: %v", err)
	}
}
