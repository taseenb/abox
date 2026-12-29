package ops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

func (w *credWorld) people() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "people"))))
}

// withRepoHost gives the world a repo host, the source forge, which an add asks for a person's account.
func (w *credWorld) withRepoHost() *credWorld {
	w.t.Helper()
	contracttest.BindRepoHost(w.t, w.root, &contracttest.RepoHostFake{
		Repos: []contracttest.FakeRepo{{Slug: "o/api", DefaultBranch: "main", CanPush: true}}, Accounts: map[string]string{"alice": "77"}})
	return w
}

// A person added and removed through the plan and its digest; a project's new list comes with its note.
func TestAPersonIsAddedAndRemoved(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t).withRepoHost()
	(&fakeApply{}).on(w)
	w.planThenApply("repos.add", `{"slug":"o/api"}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/api"]}`)

	before := w.adminText()
	p := w.plan("people.add", `{"name":"alice","ids":["github:alice"],"step":"plan"}`)
	if p.Note != "" || w.adminText() != before {
		t.Fatalf("the plan wrote or noted: %+v", p)
	}
	w.planThenApply("people.add", `{"name":"alice","ids":["github:alice"]}`)
	w.planThenApply("people.add", `{"name":"Alice","ids":["slack:U024BE7LH"]}`)
	if got := w.people(); got != `[{"name":"alice","ids":["github:alice","slack:U024BE7LH"]}]` {
		t.Fatalf("the box's list: %s", got)
	}

	const note = "shop had no list of its own. Now only the people on it can act on shop's repositories."
	if p := w.plan("people.add", `{"name":"bob","ids":["github:bob"],"project":"shop","step":"plan"}`); p.Note != note {
		t.Errorf("the plan's note: %q", p.Note)
	}
	w.planThenApply("people.add", `{"name":"bob","ids":["github:bob"],"project":"shop"}`)
	a, line := w.ask("people.list", `null`)
	l, _ := a.Result.(*PeopleList)
	if !a.OK || l.File != w.adminFile() || len(l.Lists) != 2 || l.Lists[1].Project != "shop" || l.Lists[1].People[0].Name != "bob" {
		t.Fatalf("people.list: %s", line)
	}
	if !strings.Contains(line, `"lists":[{"people":[{"name":"alice","ids":["github:alice","slack:U024BE7LH"]}],"deployed":false}`) ||
		strings.Contains(line, `"refusals`) {
		t.Errorf("people.list's answer: %s", line)
	}
	// agentd's recent refusals come with the lists: the op runs as root, which reads status.json
	status := box.AgentdStateFile(w.d.P, "status.json")
	if err := os.MkdirAll(filepath.Dir(status), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(`{"refusals":[{"at":"2026-12-19T08:00:00Z","person":"github:mallory","name":"","thread":"o/api#7","repo":"o/api"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, line := w.ask("people.list", `null`); !strings.Contains(line,
		`"refusals":[{"at":"2026-12-19T08:00:00Z","person":"github:mallory","name":"","thread":"o/api#7","repo":"o/api"}]}`) {
		t.Errorf("people.list's refusals: %s", line)
	}

	// a refusal reaches the plan as the flow says it
	a, line = w.ask("people.add", `{"name":"carol","ids":["github:ALICE"],"step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || a.Error.Detail != "github:ALICE is already on the box's list. It belongs to alice." {
		t.Errorf("a listed id: %s", line)
	}
	// an id without SOURCE: is refused, never read as the name it equals (WithoutPerson decides by the ':')
	listed := w.adminText()
	if a, line := w.ask("people.remove", `{"id":"alice","step":"plan"}`); a.OK || a.Error.Kind != KindBadRequest || a.Error.Detail != "id is SOURCE:HANDLE" || w.adminText() != listed {
		t.Errorf("an id without its source: %s", line)
	}
	w.planThenApply("people.remove", `{"id":"slack:U024BE7LH"}`)
	w.planThenApply("people.remove", `{"name":"alice"}`)
	if got := w.people(); got != `[]` {
		t.Errorf("the box's list after both: %s", got)
	}
	if a, line := w.ask("people.remove", `{"name":"alice","id":"github:alice","step":"plan"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("both a name and an id: %s", line)
	}
}

// The operation asks the repo host itself: the web's form gives a login alone.
func TestTheAddOperationStoresTheAccount(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t).withRepoHost()
	(&fakeApply{}).on(w)
	w.planThenApply("people.add", `{"name":"alice","ids":["forge:alice"]}`)
	if got := w.people(); got != `[{"name":"alice","ids":["forge:alice#77"]}]` {
		t.Fatalf("the list: %s", got)
	}
	before := w.adminText()
	a, line := w.ask("people.add", `{"name":"bob","ids":["slack:U1","forge:bob"],"step":"plan"}`)
	if a.OK || a.Error.Kind != KindRefused || !strings.Contains(a.Error.Detail, "nobody was added") || w.adminText() != before {
		t.Errorf("an account that the host can't give: %s", line)
	}
}

func TestAStaleDigestIsRefused(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t).withRepoHost()
	(&fakeApply{}).on(w)
	p := w.plan("people.add", `{"name":"alice","ids":["github:alice"],"step":"plan"}`)
	w.planThenApply("people.add", `{"name":"carol","ids":["github:carol"]}`)
	edited := w.adminText()
	a, line := w.ask("people.add", `{"name":"alice","ids":["github:alice"],"step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || w.adminText() != edited {
		t.Errorf("a stale digest: %s", line)
	}
	// projects.set's refused apply: an untyped nil (applyChange answers any), never a nil *ConfigApplied it writes to
	w.planThenApply("repos.add", `{"slug":"o/api"}`)
	w.planThenApply("projects.add", `{"name":"shop","repos":["o/api"]}`)
	p = w.plan("projects.set", `{"name":"shop","max_parallel_runs":2,"step":"plan"}`)
	w.planThenApply("people.add", `{"name":"dan","ids":["github:dan"]}`)
	edited = w.adminText()
	a, line = w.ask("projects.set", `{"name":"shop","max_parallel_runs":2,"step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || w.adminText() != edited {
		t.Errorf("projects.set's stale digest: %s", line)
	}
}

// The audit names the person, the project and the ids' sources, never a handle.
func TestThePeopleAuditHoldsNoHandle(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args any
		want string
	}{
		{PersonAddArgs{Name: "alice", IDs: []string{"github:secret-handle", "slack:U024BE7LH", "github:other"}, Project: "shop", Step: StepPlan},
			`{"name":"alice","project":"shop","sources":"github,slack","step":"plan"}`},
		{PersonRemoveArgs{ID: "github:secret-handle", Step: StepApply}, `{"sources":"github","step":"apply"}`},
		{PersonRemoveArgs{Name: "Bob Smith"}, `{}`},
	} {
		line, _ := json.Marshal(peopleAudit(c.args))
		if string(line) != c.want || strings.Contains(string(line), "handle") || strings.Contains(string(line), "U024") {
			t.Errorf("%+v: %s, want %s", c.args, line, c.want)
		}
	}
	for _, name := range []string{"people.add", "people.remove"} {
		if op, ok := Lookup(name); !ok || !op.Write || !op.Root || !op.Sensitive || !op.Plan || op.AuditArgs == nil {
			t.Errorf("%s: %+v", name, op)
		}
	}
}
