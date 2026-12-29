package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// A repository's and a project's harness: repos.set and projects.set write one the configuration holds (an
// alias written as its id), refuse one it does not (naming its ext add) and a word that names no harness, and "" takes
// it away. ext.remove refuses a harness a repository or project names, naming the command that clears it, and one a
// run is on; a run on another harness does not hold it.
func TestARepositorysAndAProjectsHarness(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	write := func(exts string) {
		t.Helper()
		doc := `{"schema_version": 4, "admin_user": "tester", "harness": "opencode", "repos": [{"slug": "o/r", "base": "main"}],
  "projects": [{"name": "shop", "repos": ["o/r"]}], "limits": {},
  "extensions": {` + exts + `"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
		if err := os.WriteFile(w.adminFile(), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(op, args, detail string) {
		t.Helper()
		if a, line := w.ask(op, args); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("%s %s: %s", op, args, line)
		}
	}
	project := func() string {
		t.Helper()
		doc, err := box.ParseDoc([]byte(w.adminText()))
		if err != nil {
			t.Fatal(err)
		}
		return string(box.FormatCompact(box.FieldOf(doc, "projects")))
	}

	write("")
	refused("repos.set", `{"slug":"o/r","fields":{"harness":"claude-code"},"step":"plan"}`,
		"claude-code is not installed. Run sudo abox ext add claude-code first.")
	refused("projects.set", `{"name":"shop","harness":"claude-code","step":"plan"}`,
		"claude-code is not installed. Run sudo abox ext add claude-code first.")
	for _, args := range []string{`{"slug":"o/r","fields":{"harness":"nope"},"step":"plan"}`, `{"slug":"o/r","fields":{"harness":7},"step":"plan"}`} {
		if a, line := w.ask("repos.set", args); a.OK || a.Error.Kind != KindBadRequest {
			t.Errorf("repos.set %s: %s", args, line)
		}
	}
	if a, line := w.ask("projects.set", `{"name":"shop","harness":"nope","step":"plan"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("projects.set nope: %s", line)
	}

	write(`"claude-code": {"models": {"default": "anthropic/claude-sonnet-5-5"}}, `)
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"harness":"claude"}}`)
	if got := w.repos(); !strings.Contains(got, `"harness":"claude-code"`) {
		t.Fatalf("repos.set harness by its alias: %s", got)
	}
	refused("ext.remove", `{"id":"claude-code","step":"plan"}`,
		"o/r runs on claude-code. Run sudo abox repos set o/r --harness '' first, then remove claude-code")
	w.planThenApply("repos.set", `{"slug":"o/r","fields":{"harness":""}}`)
	if got := w.repos(); strings.Contains(got, "harness") {
		t.Fatalf("repos.set harness \"\": %s", got)
	}

	w.planThenApply("projects.set", `{"name":"shop","harness":"claude-code"}`)
	if got := project(); !strings.Contains(got, `"harness":"claude-code"`) {
		t.Fatalf("projects.set harness: %s", got)
	}
	refused("ext.remove", `{"id":"claude-code","step":"plan"}`,
		"The project shop runs on claude-code. Run sudo abox project set shop --harness '' first, then remove claude-code")
	w.planThenApply("projects.set", `{"name":"shop","harness":""}`)
	if got := project(); strings.Contains(got, "harness") {
		t.Fatalf("projects.set harness \"\": %s", got)
	}

	status := box.AgentdStateFile(w.d.P, "status.json")
	if err := os.MkdirAll(filepath.Dir(status), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(`{"runs":[{"phase":"building","harness":"claude-code"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	refused("ext.remove", `{"id":"claude-code","step":"plan"}`,
		"A run on claude-code has not ended. Wait for it, or run sudo abox stop TASK, then remove claude-code")
	if err := os.WriteFile(status, []byte(`{"runs":[{"phase":"building","harness":"opencode"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("ext.remove", `{"id":"claude-code","step":"plan"}`); !a.OK {
		t.Errorf("ext.remove with a run on the default only: %s", line)
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	for _, want := range []string{"repos.set ok fields=harness slug=o/r step=apply", "projects.set ok harness=claude-code name=shop step=apply"} {
		if !strings.Contains(strings.Join(steps, "\n"), want) {
			t.Errorf("the audit has no %q: %v", want, steps)
		}
	}
}
