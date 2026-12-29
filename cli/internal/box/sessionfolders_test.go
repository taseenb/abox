package box

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sessionConfig() *Config {
	return &Config{
		Repos: []Repo{{Slug: "acme/web", Base: "main"}, {Slug: "acme/api", Base: "main"}, {Slug: "other/Web", Base: "dev"},
			{Slug: "solo/tool", Base: "main"}, {Slug: "acme/Scratch", Base: "main"}},
		Projects: []Project{{Name: "shop", Repos: []string{"acme/web", "acme/api", "other/web"}},
			{Name: "lab", Repos: []string{"acme/Scratch", "acme/api"}}},
	}
}

func folders(ms []Member) [][2]string {
	var out [][2]string
	for _, m := range ms {
		out = append(out, [2]string{m.Repo.Slug, m.Folder})
	}
	return out
}

// memberFolderCase is one case of cli/testdata/member-folders.json, the folder rule's vector runner/test/units.test.ts
// reads too: the configured repos, the project's members, the expected [slug, folder] pairs.
type memberFolderCase struct {
	Name    string      `json:"name"`
	Repos   []string    `json:"repos"`
	Members []string    `json:"members"`
	Folders [][2]string `json:"folders"`
}

// A member's folder is the runner's: both read cli/testdata/member-folders.json.
func TestAMembersFolderIsTheRunners(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "member-folders.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []memberFolderCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("member-folders.json holds no case")
	}
	for _, tc := range cases {
		c := &Config{}
		for _, slug := range tc.Repos {
			c.Repos = append(c.Repos, Repo{Slug: slug, Base: "main"})
		}
		got := folders(c.MembersOf(Project{Name: "p", Repos: tc.Members}))
		if !reflect.DeepEqual(got, tc.Folders) {
			t.Errorf("%s: %v, want %v", tc.Name, got, tc.Folders)
		}
	}
}

func TestASessionUnitsFolder(t *testing.T) {
	c := sessionConfig()
	u, ok := c.SessionUnitOf("Solo/Tool")
	if !ok || u.Project || u.Name != "solo/tool" || u.Folder != "solo__tool" || len(u.Members) != 1 || u.Members[0].Folder != "" || u.Start != "" {
		t.Fatalf("repository: %+v %v", u, ok)
	}
	u, ok = c.SessionUnitOf("shop")
	if !ok || !u.Project || u.Folder != "project.shop" || len(u.Members) != 3 || u.Start != "" {
		t.Fatalf("project: %+v %v", u, ok)
	}
	// one working copy: a member opens its project's folder, started in its own
	for name, start := range map[string]string{"ACME/Web": "acme__web", "other/web": "other__Web"} {
		u, ok = c.SessionUnitOf(name)
		if !ok || !u.Project || u.Name != "shop" || u.Folder != "project.shop" || len(u.Members) != 3 || u.Start != start {
			t.Fatalf("member %s: %+v %v", name, u, ok)
		}
	}
	if _, ok := c.SessionUnitOf("nope"); ok {
		t.Fatal("an unknown unit was found")
	}
	if got := c.SessionUnits(); !reflect.DeepEqual(got, []string{"acme/web", "acme/api", "other/Web", "solo/tool", "acme/Scratch", "shop", "lab"}) {
		t.Fatalf("units: %v", got)
	}
}

// Each slot's root of a project with an enabled member (project.NAME@0 to @SlotMax) and each enabled member's
// folder in it, with the name its bank takes (a member's clone folder, as the repository alone). A
// disabled member's folder gets none, and its project keeps its bank.
func TestAProjectsTrees(t *testing.T) {
	off := false
	c := &Config{Repos: []Repo{{Slug: "acme/web"}, {Slug: "other/Web"}, {Slug: "solo/tool"}, {Slug: "x/y", enabled: &off}, {Slug: "x/z"},
		{Slug: "q/r", enabled: &off}},
		Projects: []Project{{Name: "shop", Repos: []string{"acme/web", "other/web"}}, {Name: "half", Repos: []string{"x/y", "x/z"}},
			{Name: "none", Repos: []string{"q/r"}}}}
	if ps := c.MemberProjects(); len(ps) != 2 || ps[0].Name != "shop" || ps[1].Name != "half" {
		t.Fatalf("the projects: %+v", ps)
	}
	got := c.ProjectTrees("/w", nil)
	if len(got) != (SlotMax+1)*5 {
		t.Fatalf("%d trees: %+v", len(got), got)
	}
	for k := 0; k <= SlotMax; k++ {
		root := "/w/project.shop@" + string(rune('0'+k))
		want := []ProjectTree{{root, "project.shop"}, {root + "/acme__web", "acme__web"}, {root + "/other__Web", "other__Web"}}
		if !reflect.DeepEqual(got[3*k:3*k+3], want) {
			t.Errorf("slot %d: %+v, want %+v", k, got[3*k:3*k+3], want)
		}
		half := "/w/project.half@" + string(rune('0'+k))
		at := 3*(SlotMax+1) + 2*k
		if want := []ProjectTree{{half, "project.half"}, {half + "/z", "x__z"}}; !reflect.DeepEqual(got[at:at+2], want) {
			t.Errorf("half's slot %d: %+v, want %+v", k, got[at:at+2], want)
		}
	}
	if (&Config{Repos: c.Repos}).ProjectTrees("/w", nil) != nil {
		t.Error("no project, yet trees")
	}
}
