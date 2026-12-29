package box

import (
	"slices"
	"strings"
	"testing"
)

const projectsDoc = `{"schema_version": 4, "admin_user": "a", "limits": {},
  "repos": [{"slug": "o/r", "base": "main"}, {"slug": "o/Site", "base": "main", "timeout_min": 90}, {"slug": "a/b", "base": "main"}],
  "projects": [{"name": "shop", "repos": ["o/r", "O/SITE"], "max_parallel_runs": 2}, {"name": "tools", "repos": ["a/b"], "timeout_min": 30}]}`

func parsed(t *testing.T, text string) any {
	t.Helper()
	doc, err := ParseDoc([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// The rules, one problem each (the shared vectors hold the same against the runner).
func TestTheProjectRules(t *testing.T) {
	for _, tc := range []struct{ name, projects, path, message string }{
		{"valid", `[{"name": "shop", "repos": ["o/r", "o/site"], "max_parallel_runs": 4, "timeout_min": 1}]`, "", ""},
		{"not a list", `{}`, "projects", "must be a list"},
		{"a repository's short name", `[{"name": "site", "repos": ["o/site"]}]`, "", ""},
		{"bad shape", `[{"name": "Shop", "repos": ["o/r"]}]`, "projects[0].name", "must be 2 to 32 of a-z, 0-9 and -, starting with a letter"},
		{"a core word", `[{"name": "doctor", "repos": ["o/r"]}]`, "projects[0].name", "is an abox command word"},
		{"the project word", `[{"name": "project", "repos": ["o/r"]}]`, "projects[0].name", "is an abox command word"},
		{"an alias verb", `[{"name": "logout", "repos": ["o/r"]}]`, "projects[0].name", "is a harness alias verb"},
		{"a repeat", `[{"name": "shop", "repos": ["o/r"]}, {"name": "shop", "repos": ["a/b"]}]`, "projects[1].name", "repeats projects[0]"},
		{"no members", `[{"name": "shop", "repos": []}]`, "projects[0].repos", "must be a list of one or more repositories"},
		{"not configured", `[{"name": "shop", "repos": ["o/x"]}]`, "projects[0].repos[0]", "is not in repos"},
		{"a repeated member", `[{"name": "shop", "repos": ["o/r", "O/r"]}]`, "projects[0].repos[1]", "repeats projects[0].repos[0]"},
		{"in two projects", `[{"name": "shop", "repos": ["o/r"]}, {"name": "tools", "repos": ["O/R"]}]`, "projects[1].repos[0]", "is already in projects[0] (shop)"},
		{"max_parallel_runs 0", `[{"name": "shop", "repos": ["o/r"], "max_parallel_runs": 0}]`, "projects[0].max_parallel_runs", "must be a whole number from 1 to 4"},
		{"max_parallel_runs 5", `[{"name": "shop", "repos": ["o/r"], "max_parallel_runs": 5}]`, "projects[0].max_parallel_runs", "must be a whole number from 1 to 4"},
		{"timeout_min 0", `[{"name": "shop", "repos": ["o/r"], "timeout_min": 0}]`, "projects[0].timeout_min", "must be a positive number"},
		{"an unknown key", `[{"name": "shop", "repos": ["o/r"], "slots": 1}]`, "projects.0.slots", "unknown key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parsed(t, strings.Replace(projectsDoc, `"projects": [{"name": "shop", "repos": ["o/r", "O/SITE"], "max_parallel_runs": 2}, {"name": "tools", "repos": ["a/b"], "timeout_min": 30}]`, `"projects": `+tc.projects, 1))
			got := Validate(doc)
			if tc.path == "" {
				if len(got) != 0 {
					t.Fatalf("problems %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Path != tc.path || got[0].Message != tc.message {
				t.Fatalf("problems %v, want %s: %s", got, tc.path, tc.message)
			}
		})
	}
	if got := Validate(parsed(t, projectsDoc)); len(got) != 0 {
		t.Fatalf("the fixture: %v", got)
	}
}

func TestTheProjectReads(t *testing.T) {
	c := ConfigFrom(parsed(t, projectsDoc))
	if len(c.Projects) != 2 {
		t.Fatalf("projects %+v", c.Projects)
	}
	shop, ok := c.ProjectNamed("shop")
	if !ok || shop.MaxParallelRuns != "2" || shop.OwnTimeoutMin() != "" || shop.TimeoutMin() != "90" {
		t.Errorf("shop = %+v (timeout %q)", shop, shop.TimeoutMin())
	}
	tools, _ := c.ProjectNamed("tools")
	if tools.TimeoutMin() != "30" {
		t.Errorf("tools' timeout %q, want its own 30", tools.TimeoutMin())
	}
	if p, ok := c.ProjectOf("o/site"); !ok || p.Name != "shop" {
		t.Errorf("ProjectOf(o/site) = %+v, %v", p, ok)
	}
	if _, ok := c.ProjectOf("o/x"); ok {
		t.Error("o/x is in no project")
	}
	if _, ok := c.ProjectNamed("nope"); ok {
		t.Error("no project is called nope")
	}
	// a member without its own limit counts as the default
	c = ConfigFrom(parsed(t, `{"repos": [{"slug": "o/r", "timeout_min": 20}, {"slug": "a/b"}], "projects": [{"name": "x", "repos": ["o/r", "a/b"]}]}`))
	if got := c.Projects[0].TimeoutMin(); got != "60" {
		t.Errorf("timeout %q, want the default 60", got)
	}
}

func TestTheProjectEdits(t *testing.T) {
	two, zero := 2, 0
	for _, tc := range []struct {
		name      string
		edit      func(d *ConfigDoc) (found, ok bool)
		found, ok bool
		want      string
	}{
		{"add", func(d *ConfigDoc) (bool, bool) { return true, d.AddProject("ops", []string{"a/b"}, 3, 0) }, true, true,
			`{"name":"ops","repos":["a/b"],"max_parallel_runs":3}`},
		{"drop", func(d *ConfigDoc) (bool, bool) { return d.DropProject("shop") }, true, true,
			`{"name":"tools","repos":["a/b"],"timeout_min":30}`},
		{"drop none", func(d *ConfigDoc) (bool, bool) { return d.DropProject("nope") }, false, true, `"name":"shop"`},
		{"set members", func(d *ConfigDoc) (bool, bool) {
			return d.SetProject("shop", ProjectFields{Add: []string{"a/b", "o/R"}, Remove: []string{"o/site"}})
		}, true, true, `{"name":"shop","repos":["o/r","a/b"],"max_parallel_runs":2}`},
		{"set fields", func(d *ConfigDoc) (bool, bool) {
			return d.SetProject("shop", ProjectFields{MaxParallelRuns: &zero, TimeoutMin: &two})
		}, true, true, `{"name":"shop","repos":["o/r","O/SITE"],"timeout_min":2}`},
		{"set none", func(d *ConfigDoc) (bool, bool) { return d.SetProject("nope", ProjectFields{TimeoutMin: &two}) }, false, true, `"name":"shop"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := EditConfig(parsed(t, projectsDoc))
			found, ok := tc.edit(d)
			if found != tc.found || ok != tc.ok {
				t.Fatalf("found, ok = %v, %v", found, ok)
			}
			flat := strings.Join(strings.Fields(string(d.Bytes())), "")
			if !strings.Contains(flat, tc.want) {
				t.Errorf("%s does not hold %s", flat, tc.want)
			}
		})
	}
	d := EditConfig(parsed(t, projectsDoc))
	d.DropProject("shop")
	d.DropProject("tools")
	if strings.Contains(string(d.Bytes()), "projects") {
		t.Errorf("the last project gone, the key stays: %s", d.Bytes())
	}
	has := func() bool { _, ok := ConfigFrom(d.Doc()).ProjectNamed("shop"); return ok }
	if has() || !d.AddProject("shop", []string{"o/r"}, 0, 0) || !has() {
		t.Error("AddProject on a file without projects")
	}
	if _, ok := EditConfig(parsed(t, `{"projects": 1}`)).DropProject("x"); ok {
		t.Error("projects not a list: ok")
	}
	if got := ProjectFieldNames(ProjectFields{Add: []string{"a/b"}, TimeoutMin: &two}); !slices.Equal(got, []string{"added a/b", "timeout_min"}) {
		t.Errorf("field names %v", got)
	}
}
