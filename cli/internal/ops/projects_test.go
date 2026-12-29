package ops

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

func (w *credWorld) projects() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "projects"))))
}

func TestAProjectIsAddedChangedAndRemoved(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	w.planThenApply("repos.add", `{"slug":"o/api"}`)
	w.planThenApply("repos.add", `{"slug":"o/web","base":"main"}`)
	if a, line := w.ask("projects.list", `null`); !a.OK || a.Result.(*ProjectsList).File != w.adminFile() ||
		len(a.Result.(*ProjectsList).Projects) != 0 {
		t.Fatalf("%s", line)
	}

	before := w.adminText()
	p := w.plan("projects.add", `{"name":"shop","repos":["O/API","o/web"],"max_parallel_runs":2,"step":"plan"}`)
	if !p.Plan.Valid || p.Digest == "" || strings.Join(p.Plan.Projects.Added, ",") != "shop" || w.adminText() != before {
		t.Fatalf("the plan: %+v", p.Plan)
	}
	w.planThenApply("projects.add", `{"name":"shop","repos":["O/API","o/web"],"max_parallel_runs":2}`)
	if got := w.projects(); got != `[{"name":"shop","repos":["o/api","o/web"],"max_parallel_runs":2}]` {
		t.Fatalf("the entry: %s", got)
	}
	a, line := w.ask("projects.list", `null`)
	if l := a.Result.(*ProjectsList); !a.OK || len(l.Projects) != 1 || l.Projects[0].Name != "shop" || l.Projects[0].Deployed ||
		l.Projects[0].MaxParallelRuns != "2" || l.Projects[0].TimeoutMin != "" || l.Projects[0].EffectiveTimeoutMin != "60" {
		t.Errorf("projects.list: %s", line)
	}
	if !strings.Contains(line, `"repos":["o/api","o/web"]`) || !strings.Contains(line, `"deployed":false`) {
		t.Errorf("projects.list's answer: %s", line)
	}
	a, line = w.ask("repos.list", `null`)
	if l := a.Result.(*ReposList); !a.OK || len(l.Repos) != 2 || l.Repos[0].Project != "shop" || l.Repos[1].Project != "shop" ||
		!strings.Contains(line, `"project":"shop"`) {
		t.Errorf("repos.list's project: %s", line)
	}

	// a member is taken out of its project before it can be removed
	a, line = w.ask("repos.remove", `{"slug":"o/web","step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "o/web is in the project shop. Run abox project set shop --remove o/web first" {
		t.Errorf("removing a member: %s", line)
	}

	w.planThenApply("projects.set", `{"name":"shop","remove":["O/WEB"],"timeout_min":90,"max_parallel_runs":0}`)
	if got := w.projects(); got != `[{"name":"shop","repos":["o/api"],"timeout_min":90}]` {
		t.Fatalf("projects.set: %s", got)
	}
	w.planThenApply("projects.set", `{"name":"shop","add":["O/Web"],"timeout_min":0}`)
	if got := w.projects(); got != `[{"name":"shop","repos":["o/api","o/web"]}]` {
		t.Fatalf("projects.set add: %s", got)
	}
	if a, line := w.ask("repos.list", `null`); !a.OK || a.Result.(*ReposList).Repos[1].Project != "shop" {
		t.Errorf("repos.list after set: %s", line)
	}

	// the deployed configuration holds the project as it is
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(`{"repos": [{"slug": "o/api"}, {"slug": "o/web"}], "projects": [{"name": "shop", "repos": ["O/API", "o/web"]}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("projects.list", `null`); !a.OK || !a.Result.(*ProjectsList).Projects[0].Deployed {
		t.Errorf("deployed: %s", line)
	}
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(`{"repos": [{"slug": "o/api"}], "projects": [{"name": "shop", "repos": ["o/api"]}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("projects.list", `null`); !a.OK || a.Result.(*ProjectsList).Projects[0].Deployed {
		t.Errorf("deployed with other members: %s", line)
	}

	w.planThenApply("projects.remove", `{"name":"shop"}`)
	if got := w.projects(); got != "null" || strings.Contains(w.adminText(), "projects") {
		t.Errorf("projects.remove left %s", got)
	}
	w.planThenApply("repos.remove", `{"slug":"o/web"}`)

	var steps []string
	for _, e := range w.audit() {
		if strings.HasPrefix(e.Op, "projects.") {
			steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
		}
	}
	want := "projects.add ok name=shop repos=O/API,o/web step=plan\n" +
		"projects.add ok name=shop repos=O/API,o/web step=plan\n" +
		"projects.add ok name=shop repos=O/API,o/web step=apply\n" +
		"projects.set ok name=shop remove=O/WEB step=plan\n" +
		"projects.set ok name=shop remove=O/WEB step=apply\n" +
		"projects.set ok add=O/Web name=shop step=plan\n" +
		"projects.set ok add=O/Web name=shop step=apply\n" +
		"projects.remove ok name=shop step=plan\n" +
		"projects.remove ok name=shop step=apply"
	if got := strings.Join(steps, "\n"); got != want {
		t.Errorf("the audit:\n%s\nwant\n%s", got, want)
	}
}

// What the flow or the validator refuses never reaches the file: the flow's words come back as they are.
func TestAProjectIsRefusedWithItsReason(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	w.planThenApply("repos.add", `{"slug":"o/api"}`)
	w.planThenApply("repos.add", `{"slug":"o/web"}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/api"]}`)
	before := w.adminText()

	// P-Q1's refusals, in its words, before any plan
	for args, detail := range map[string]string{
		`{"name":"shop","repos":["o/web"],"step":"plan"}`: "A project named shop already exists. Run abox project set shop to change it.",
		`{"name":"Shop2","repos":["o/web"],"step":"plan"}`: "Shop2 is not a valid project name. " +
			"Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter.",
		`{"name":"status","repos":["o/web"],"step":"plan"}`:   "status is an abox command, so it cannot name a project. Choose another name.",
		`{"name":"site","repos":["o/missing"],"step":"plan"}`: "o/missing is not a configured repository. Run abox repos add o/missing first.",
		`{"name":"site","repos":["o/api"],"step":"plan"}`:     "o/api is in the project shop. Run abox project set shop --remove o/api first.",
	} {
		if a, line := w.ask("projects.add", args); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("projects.add %s: %s", args, line)
		}
	}
	for args, detail := range map[string]string{
		`{"name":"shop","add":["o/missing"],"step":"plan"}`: "o/missing is not a configured repository. Run abox repos add o/missing first.",
		`{"name":"shop","remove":["o/api"],"step":"plan"}`: "o/api is the only repository of shop. " +
			"Run abox project remove shop to remove the project.",
	} {
		if a, line := w.ask("projects.set", args); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("projects.set %s: %s", args, line)
		}
	}
	for op, args := range map[string]string{
		"projects.set":    `{"name":"nope","timeout_min":5,"step":"plan"}`,
		"projects.remove": `{"name":"nope","step":"plan"}`,
	} {
		if a, line := w.ask(op, args); a.OK || a.Error.Kind != KindRefused ||
			a.Error.Detail != "no project named nope. Run abox project list to see them" {
			t.Errorf("%s of an unknown project: %s", op, line)
		}
	}

	// the validator's refusals, behind the flow's: the plan is not valid and has no digest
	for args, want := range map[string]string{
		`{"name":"site","repos":["o/web"],"max_parallel_runs":5,"step":"plan"}`: "projects[1].max_parallel_runs",
		`{"name":"site","repos":["o/web"],"timeout_min":-1,"step":"plan"}`:      "projects[1].timeout_min",
	} {
		a, line := w.ask("projects.add", args)
		if !a.OK || a.Result.(*Planned).Plan.Valid || a.Result.(*Planned).Digest != "" ||
			!strings.Contains(problemWords(a.Result.(*Planned).Plan.Problems), want) {
			t.Errorf("projects.add %s: %s", args, line)
		}
	}
	// a project may be named like a repository's short name
	if a, line := w.ask("projects.add", `{"name":"api","repos":["o/web"],"step":"plan"}`); !a.OK || !a.Result.(*Planned).Plan.Valid {
		t.Errorf("a project named like o/api: %s", line)
	}

	// strict arguments, and a change named
	for op, args := range map[string]string{
		"projects.list":   `{"name":"shop"}`,
		"projects.add":    `{"name":"site","repos":["o/web"],"color":"red","step":"plan"}`,
		"projects.add#2":  `{"name":"site","repos":[],"step":"plan"}`,
		"projects.add#3":  `{"name":"site","repos":["o/web"],"max_parallel_runs":"2","step":"plan"}`,
		"projects.set#2":  `{"name":"shop","fields":{"timeout_min":5},"step":"plan"}`,
		"projects.remove": `{"name":"shop","force":true,"step":"plan"}`,
		"projects.add#4":  `{"name":"site","repos":["o/web"],"step":"apply"}`,
		"projects.set#3":  `{"name":"shop","timeout_min":5,"step":"later"}`,
	} {
		op, _, _ = strings.Cut(op, "#")
		if a, line := w.ask(op, args); a.OK || a.Error.Kind != KindBadRequest {
			t.Errorf("%s %s: %s", op, args, line)
		}
	}
	if w.adminText() != before {
		t.Errorf("a refusal wrote: %s", w.projects())
	}
}

// A repository in another project moves in one edit when the request says so; without move, or when it would
// leave the other project with no repository, it is refused in P-Q1's words.
func TestAMoveBetweenProjectsIsOneEdit(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	for _, slug := range []string{"o/api", "o/web", "o/lib"} {
		w.planThenApply("repos.add", `{"slug":"`+slug+`"}`)
	}
	w.planThenApply("projects.add", `{"name":"tools","repos":["o/api","o/lib"]}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/web"]}`)
	before := w.adminText()

	if a, line := w.ask("projects.set", `{"name":"shop","add":["o/api"],"step":"plan"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "o/api is in the project tools. Run abox project set shop --add o/api --yes to move it." {
		t.Errorf("without move: %s", line)
	}
	if a, line := w.ask("projects.set", `{"name":"shop","add":["o/api","o/lib"],"move":true,"step":"plan"}`); a.OK ||
		a.Error.Kind != KindRefused || a.Error.Detail != "o/api and o/lib are the only repositories of tools. Run abox project remove tools first." {
		t.Errorf("emptying tools: %s", line)
	}
	if w.adminText() != before {
		t.Fatalf("a refusal wrote: %s", w.projects())
	}

	p, applied := w.planThenApply("projects.set", `{"name":"shop","add":["o/api"],"move":true}`)
	want := []repoflow.Move{{Repo: "o/api", From: "tools", To: "shop"}}
	if !reflect.DeepEqual(p.Moves, want) || !reflect.DeepEqual(applied.Moves, want) || want[0].String() != "moves o/api from tools to shop" {
		t.Errorf("moves: plan %+v, applied %+v", p.Moves, applied.Moves)
	}
	if got := w.projects(); got != `[{"name":"tools","repos":["o/lib"]},{"name":"shop","repos":["o/web","o/api"]}]` {
		t.Errorf("after the move: %s", got)
	}
}
