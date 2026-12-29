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

// A project added, changed and removed in the admin's file; a member's repository is not removed until it is out.
func TestAProjectIsAddedSetAndRemovedAndHoldsItsMembers(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	home := filepath.Join(root, "home", "tester")
	file := filepath.Join(home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "<ROOT>", root)
	text = strings.Replace(text, `"repos": []`, `"repos": [{"slug": "o/Site", "base": "main", "timeout_min": 90}, {"slug": "a/b", "base": "main"}]`, 1)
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

	added, err := addProject(ctx, e, repoflow.NewProject{Name: "shop", Repos: []string{"o/site"}, MaxParallelRuns: 2})
	if err != nil {
		t.Fatalf("add: %v (stderr %q)", err, h.Err.String())
	}
	if added.Name != "shop" || strings.Join(added.Repos, ",") != "o/Site" {
		t.Errorf("added = %+v (members as repos[] writes them)", added)
	}
	// P-Q1's refusals, before the edit: nothing printed, nothing written
	before, _ := os.ReadFile(file)
	for _, c := range []struct {
		p    repoflow.NewProject
		want string
	}{
		{repoflow.NewProject{Name: "shop", Repos: []string{"a/b"}}, "A project named shop already exists. Run abox project set shop to change it."},
		{repoflow.NewProject{Name: "status", Repos: []string{"a/b"}}, "status is an abox command, so it cannot name a project. Choose another name."},
		{repoflow.NewProject{Name: "login", Repos: []string{"a/b"}}, "login is an abox command, so it cannot name a project. Choose another name."},
		{repoflow.NewProject{Name: "Shop", Repos: []string{"a/b"}},
			"Shop is not a valid project name. Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter."},
		{repoflow.NewProject{Name: "two", Repos: []string{"x/y"}}, "x/y is not a configured repository. Run abox repos add x/y first."},
		{repoflow.NewProject{Name: "web2", Repos: []string{"O/SITE"}}, "o/Site is in the project shop. Run abox project set shop --remove o/Site first."},
	} {
		_, err = addProject(ctx, e, c.p)
		refused(err, c.want)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) || h.Err.String() != "" {
		t.Errorf("a refusal wrote or printed: %q", h.Err.String())
	}

	_, err = removeRepo(ctx, e, "o/site")
	refused(err, "o/site is the only member of the project shop. Run abox project remove shop first")

	two := 2
	set, err := setProject(ctx, e, "shop", box.ProjectFields{Add: []string{"A/B"}, TimeoutMin: &two})
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if strings.Join(set.Fields, "; ") != "added a/b; timeout_min" {
		t.Errorf("set = %+v", set)
	}
	_, err = removeRepo(ctx, e, "o/site")
	refused(err, "o/site is in the project shop. Run abox project set shop --remove o/site first")
	_, err = setProject(ctx, e, "nope", box.ProjectFields{TimeoutMin: &two})
	refused(err, "no project named nope. Run abox project list to see them")
	_, err = setProject(ctx, e, "shop", box.ProjectFields{Add: []string{"x/y"}})
	refused(err, "x/y is not a configured repository. Run abox repos add x/y first.")
	_, err = setProject(ctx, e, "shop", box.ProjectFields{Remove: []string{"O/SITE", "a/b"}})
	refused(err, "o/Site and a/b are the only repositories of shop. Run abox project remove shop to remove the project.")

	list, err := repoflow.ReadProjects(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	shop, err := list.Named("shop")
	if err != nil || strings.Join(shop.Repos, ",") != "o/Site,a/b" || shop.MaxParallelRuns != "2" || shop.TimeoutMin != "2" ||
		shop.EffectiveTimeoutMin != "2" {
		t.Errorf("shop = %+v, %v", shop, err)
	}
	_, err = list.Named("nope")
	refused(err, "no project named nope. Run abox project list to see them")

	if _, err := removeProject(ctx, e, "shop"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	_, err = removeProject(ctx, e, "shop")
	refused(err, "no project named shop. Run abox project list to see them")
	if _, err := removeRepo(ctx, e, "o/site"); err != nil {
		t.Fatalf("remove the repository once out of the project: %v", err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "projects") || strings.Contains(string(got), "o/Site") {
		t.Errorf("the file still holds the project or o/Site:\n%s", got)
	}
}

// A project may be named like a repository's short name; a repository in another project moves in one edit when the
// request says so, and is refused without it or when it would leave the other project with none.
func TestAMoveIsOneEditAndAShortNameNamesAProject(t *testing.T) {
	root := clitest.MakeBox(t, t.TempDir())
	home := filepath.Join(root, "home", "tester")
	file := filepath.Join(home, ".abox", "config.json")
	data, err := clitest.ReadGolden(t, filepath.Join(clitest.BoxGoldenDir(t), "fixtures", "config", "admin.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "<ROOT>", root)
	text = strings.Replace(text, `"repos": []`, `"repos": [{"slug": "acme/api", "base": "main"}, {"slug": "acme/shop", "base": "main"}, `+
		`{"slug": "acme/lib", "base": "main"}]`, 1)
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

	for _, p := range []repoflow.NewProject{{Name: "tools", Repos: []string{"acme/api", "acme/lib"}}, {Name: "shop", Repos: []string{"acme/shop"}}} {
		if _, err := addProject(ctx, e, p); err != nil {
			t.Fatalf("add %s (named like acme/shop's short name): %v (stderr %q)", p.Name, err, h.Err.String())
		}
	}
	_, err = setProject(ctx, e, "shop", box.ProjectFields{Add: []string{"acme/api"}})
	if err == nil || err.Error() != "acme/api is in the project tools. Run abox project set shop --add acme/api --yes to move it." {
		t.Errorf("without move: %v", err)
	}
	_, err = setProject(ctx, e, "shop", box.ProjectFields{Add: []string{"acme/api", "acme/lib"}, Move: true})
	if err == nil || err.Error() != "acme/api and acme/lib are the only repositories of tools. Run abox project remove tools first." {
		t.Errorf("emptying tools: %v", err)
	}
	set, err := setProject(ctx, e, "shop", box.ProjectFields{Add: []string{"ACME/API"}, Move: true})
	if err != nil {
		t.Fatalf("move: %v (stderr %q)", err, h.Err.String())
	}
	if strings.Join(set.Fields, "; ") != "moved acme/api from tools" || len(set.Moves) != 1 ||
		set.Moves[0].String() != "moves acme/api from tools to shop" {
		t.Errorf("set = %+v", set)
	}
	list, err := repoflow.ReadProjects(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	tools, _ := list.Named("tools")
	shop, _ := list.Named("shop")
	if strings.Join(tools.Repos, ",") != "acme/lib" || strings.Join(shop.Repos, ",") != "acme/shop,acme/api" {
		t.Errorf("tools %v, shop %v", tools.Repos, shop.Repos)
	}
}
