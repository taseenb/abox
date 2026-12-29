package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// inFlight writes agentd's status with one run of project in flight.
func (w *credWorld) inFlight(run, project string) {
	w.t.Helper()
	dir := box.AgentdStateDir(w.d.P)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	status := `{"state":"running","runs":[{"run_id":"` + run + `","repo":"o/api","project":"` + project + `","phase":"build"}]}`
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func TestAProjectIsRenamedAndItsThreadsFollow(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	for _, slug := range []string{"o/api", "o/web"} {
		w.planThenApply("repos.add", `{"slug":"`+slug+`"}`)
	}
	w.planThenApply("projects.add", `{"name":"tools","repos":["o/api"]}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/web"]}`)
	before := w.adminText()

	for _, c := range []struct{ args, want string }{
		{`{"name":"nope","new":"store"}`, "no project named nope. Run abox project list to see them"},
		{`{"name":"shop","new":"Store"}`, "Store is not a valid project name. Use 2 to 32 lowercase letters, digits and hyphens, starting with a letter."},
		{`{"name":"shop","new":"status"}`, "status is an abox command, so it cannot name a project. Choose another name."},
		{`{"name":"shop","new":"tools"}`, "A project named tools already exists. Run abox project set tools to change it."},
	} {
		a, line := w.ask("projects.rename", strings.TrimSuffix(c.args, "}")+`,"step":"plan"}`)
		if a.OK || a.Error.Detail != c.want {
			t.Errorf("%s: %s", c.args, line)
		}
	}
	renames := box.ProjectRenamesFile(w.d.P)
	if w.adminText() != before {
		t.Fatalf("a refusal wrote: %s", w.projects())
	}
	if _, err := os.Stat(renames); err == nil {
		t.Fatal("a refusal left a rename")
	}

	w.planThenApply("projects.rename", `{"name":"shop","new":"store"}`)
	if got := w.projects(); got != `[{"name":"tools","repos":["o/api"]},{"name":"store","repos":["o/web"]}]` {
		t.Errorf("after the rename: %s", got)
	}
	data, err := os.ReadFile(renames)
	if err != nil || !strings.Contains(string(data), `"from": "shop"`) || !strings.Contains(string(data), `"to": "store"`) {
		t.Errorf("the renames file: %s %v", data, err)
	}
}

func TestARunInFlightHoldsItsProject(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	for _, slug := range []string{"o/api", "o/web", "o/lib"} {
		w.planThenApply("repos.add", `{"slug":"`+slug+`"}`)
	}
	w.planThenApply("projects.add", `{"name":"tools","repos":["o/api","o/lib"]}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/web"]}`)
	before := w.adminText()
	w.inFlight(runB, "tools")

	if a, line := w.ask("projects.rename", `{"name":"tools","new":"kit","step":"plan"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "A run of tools is in flight. Wait for it, or run sudo abox stop "+runB+"." {
		t.Errorf("rename in flight: %s", line)
	}
	if a, line := w.ask("projects.set", `{"name":"shop","add":["o/api"],"move":true,"step":"plan"}`); a.OK ||
		a.Error.Kind != KindRefused || a.Error.Detail != "A run of tools is working on o/api. Wait for it, or run sudo abox stop "+runB+"." {
		t.Errorf("move in flight: %s", line)
	}
	if w.adminText() != before {
		t.Fatalf("a refusal wrote: %s", w.projects())
	}
	// a run of another project holds neither
	w.inFlight(runB, "shop")
	w.planThenApply("projects.rename", `{"name":"tools","new":"kit"}`)
}
