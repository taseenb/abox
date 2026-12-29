package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/sys"
)

// harness.show names the default (the file's one harness when it names none) and the release's harnesses by name;
// harness.default refuses what is not a harness and one not installed (naming its ext add), and writes the root harness
// through a plan.
func TestTheDefaultHarnessIsShownAndSet(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	a, line := w.ask("harness.show", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	s := a.Result.(*HarnessShow)
	want := []HarnessEntry{{ID: "claude-code", Name: "Claude"}, {ID: "opencode", Name: "OpenCode", Installed: true, Default: true, Model: "deepseek/deepseek-flash"}}
	if s.Default != "opencode" || len(s.Harnesses) != 2 || s.Harnesses[0] != want[0] || s.Harnesses[1] != want[1] ||
		s.NameOf("opencode") != "OpenCode (opencode)" {
		t.Fatalf("harness.show: %s", line)
	}

	for args, words := range map[string]struct {
		kind   Kind
		detail string
	}{
		`{"id":"nope","step":"plan"}`:        {KindBadRequest, "id is a harness's id (" + strings.Join(box.HarnessIDs(), " or ") + ")"},
		`{"id":"claude-code","step":"plan"}`: {KindRefused, "claude-code is not installed. Run sudo abox ext add claude-code"},
	} {
		if a, line := w.ask("harness.default", args); a.OK || a.Error.Kind != words.kind || a.Error.Detail != words.detail {
			t.Errorf("%s: %s", args, line)
		}
	}
	if w.adminText() != adminBefore {
		t.Fatalf("refused, yet the config is\n%s", w.adminText())
	}

	// the file names no harness yet: the default written is the root key, after admin_user
	w.planThenApply("harness.default", `{"id":"opencode"}`)
	if got := w.adminText(); !strings.Contains(got, `"admin_user": "tester",`+"\n"+`  "harness": "opencode",`) {
		t.Fatalf("after harness.default:\n%s", got)
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	all := strings.Join(steps, "\n")
	for _, want := range []string{"harness.default refused id=claude-code step=plan", "harness.default ok id=opencode step=apply"} {
		if !strings.Contains(all, want) {
			t.Errorf("the audit has no %q:\n%s", want, all)
		}
	}
}

// harness.default refuses a harness with no default model: as the default it would run nothing; the
// refusal names the model set that gives it one. With a model it plans; harness.show carries each installed one's model.
func TestAHarnessWithNoModelIsNotMadeTheDefault(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	write := func(claude string) {
		t.Helper()
		text := `{"schema_version": 4, "admin_user": "tester", "harness": "opencode", "repos": [], "limits": {},
  "extensions": {"claude-code": ` + claude + `, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
		if err := os.WriteFile(w.adminFile(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{}`)
	a, line := w.ask("harness.show", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if s := a.Result.(*HarnessShow); s.ModelOf("claude-code") != "" || s.ModelOf("opencode") != "deepseek/deepseek-flash" ||
		!strings.Contains(line, `"id":"opencode","name":"OpenCode","installed":true,"default":true,"model":"deepseek/deepseek-flash"`) ||
		!strings.Contains(line, `"id":"claude-code","name":"Claude","installed":true,"default":false}`) {
		t.Fatalf("harness.show: %s", line)
	}
	before := w.adminText()
	if a, line := w.ask("harness.default", `{"id":"claude-code","step":"plan"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "claude-code has no model, so the runs that name no harness would run nothing. "+
			"Run sudo abox model set --harness claude-code default PROVIDER/MODEL first" ||
		a.Error.Hint != "Choose its default model on the Models page first." {
		t.Fatalf("a harness with no model: %s", line)
	}
	if w.adminText() != before {
		t.Fatalf("refused, yet the config is\n%s", w.adminText())
	}
	// the default itself is never refused for it: making it the default again changes nothing
	if a, line := w.ask("harness.default", `{"id":"opencode","step":"plan"}`); !a.OK {
		t.Errorf("the default again: %s", line)
	}
	write(`{"models": {"default": "anthropic/claude-sonnet-5-5"}}`)
	if a, line := w.ask("harness.default", `{"id":"claude-code","step":"plan"}`); !a.OK {
		t.Fatalf("a harness with a model: %s", line)
	}
}

// model.show, model.set and catalog.models take the harness: none and the installed one (the default)
// act on the default; a word that is no harness is a bad request, a harness not installed is refused naming its ext add,
// and one held beside the default is the catalog's only.
func TestTheModelOpsTakeTheHarness(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	for _, op := range []string{"model.show", "catalog.models"} {
		for _, args := range []string{`null`, `{"harness":"opencode"}`} {
			if a, line := w.ask(op, args); !a.OK {
				t.Errorf("%s %s: %s", op, args, line)
			}
		}
	}
	for args, words := range map[string]struct {
		kind   Kind
		detail string
	}{
		`{"harness":"nope"}`:        {KindBadRequest, "harness is a harness's id (" + strings.Join(box.HarnessIDs(), " or ") + ")"},
		`{"harness":"claude-code"}`: {KindRefused, "claude-code is not installed. Run sudo abox ext add claude-code"},
	} {
		for _, op := range []string{"model.show", "catalog.models"} {
			if a, line := w.ask(op, args); a.OK || a.Error.Kind != words.kind || a.Error.Detail != words.detail {
				t.Errorf("%s %s: %s", op, args, line)
			}
		}
		set := strings.TrimSuffix(args, "}") + `,"target":"small","ref":"acme/big","step":"plan"}`
		if a, line := w.ask("model.set", set); a.OK || a.Error.Kind != words.kind || a.Error.Detail != words.detail {
			t.Errorf("model.set %s: %s", set, line)
		}
	}
	if a, line := w.ask("model.set", `{"harness":"opencode","target":"small","ref":"acme/big","step":"plan"}`); !a.OK {
		t.Errorf("model.set on the default: %s", line)
	}

}

// model.show and model.set act on a harness held beside the default: its models, checked on its own
// catalog, with its own sign-in; the default's models stay as they were.
func TestTheModelOpsActOnAnotherHarnesssModels(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	clitest.WithHarness(t, w.root, "claude-code")
	w.h.Runner.CatalogServes("", "claude-code")
	for file, text := range map[string]string{
		w.adminFile(): `{"schema_version": 4, "admin_user": "tester", "harness": "opencode", "repos": [], "limits": {},
  "extensions": {"claude-code": {}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`,
		w.d.P.ConfigDeployed: `{"schema_version": 4, "harness": "opencode",
  "extensions": {"claude-code": {}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`,
	} {
		if err := os.WriteFile(file, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	show := func(args string) *creds.ModelShow {
		t.Helper()
		a, line := w.ask("model.show", args)
		if !a.OK {
			t.Fatalf("model.show %s: %s", args, line)
		}
		return a.Result.(*creds.ModelShow)
	}
	if s := show(`{"harness":"claude-code"}`); s.HarnessID != "claude-code" || s.Default || s.Harness != "Claude" || len(s.Models) != 0 || s.HasDefault {
		t.Errorf("Claude's models before: %+v", s)
	}
	if s := show(`null`); s.HarnessID != "opencode" || !s.Default || s.Harness != "OpenCode" || len(s.Models) != 1 {
		t.Errorf("the default's models: %+v", s)
	}

	a, line := w.set(`{"harness":"claude-code","target":"default","ref":"anthropic/claude-sonnet-5-5"}`)
	if !a.OK {
		t.Fatalf("model.set of Claude's default: %s", line)
	}
	if res := a.Result.(*ModelSet); res.Ref != "anthropic/claude-sonnet-5-5" || res.Found == nil || !*res.Found {
		t.Errorf("model.set: %s", line)
	}
	data, err := os.ReadFile(w.adminFile())
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := box.ParseDoc(data)
	claude := box.FormatCompact(box.FieldOf(box.FieldOf(box.FieldOf(doc, "extensions"), "claude-code"), "models"))
	if got := strings.TrimSpace(string(claude)); got != `{"default":"anthropic/claude-sonnet-5-5"}` {
		t.Errorf("Claude's models in the admin's file: %s", got)
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash"}` {
		t.Errorf("the default's models changed: %s", got)
	}
	// a model Claude's catalog does not have is refused, as the default's are
	if a, line := w.ask("model.set", `{"harness":"claude-code","target":"small","ref":"deepseek/deepseek-flash","step":"plan"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("a model not in Claude's catalog: %s", line)
	}
}

// ext.remove guards a harness: an open session of it, and a run in flight (or waiting) while it is the
// default, refuse the removal; the default is not removed while another harness is installed (the refusal names harness
// default); the other harness, and the last one, may go.
func TestRemovingAHarnessIsGuarded(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	refused := func(id, detail string) {
		t.Helper()
		if a, line := w.ask("ext.remove", `{"id":"`+id+`","step":"plan"}`); a.OK || a.Error.Kind != KindRefused || a.Error.Detail != detail {
			t.Errorf("ext.remove %s: %s", id, line)
		}
	}
	planned := func(id string) {
		t.Helper()
		if a, line := w.ask("ext.remove", `{"id":"`+id+`","step":"plan"}`); !a.OK {
			t.Errorf("ext.remove %s: %s", id, line)
		}
	}

	open := ""
	w.h.Runner.OnFirst(func(c sys.Cmd) bool {
		return c.Name == "systemctl" && len(c.Args) > 0 && c.Args[0] == "list-units" && open != ""
	}).Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(box.DevUnitPrefix + "session-" + open + "-1a2b.service loaded active running abox session\n")}
	})
	open = "opencode"
	refused("opencode", "A session of opencode is open. Close it, then remove opencode")
	open = ""

	status := box.AgentdStateFile(w.d.P, "status.json")
	if err := os.MkdirAll(filepath.Dir(status), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(`{"runs":[{"phase":"building"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	refused("opencode", "A run on opencode has not ended. Wait for it, or run sudo abox stop TASK, then remove opencode")
	// a run waiting for a slot starts on the harness later
	if err := os.WriteFile(status, []byte(`{"runs":[{"phase":"waiting"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	refused("opencode", "A run on opencode has not ended. Wait for it, or run sudo abox stop TASK, then remove opencode")
	if err := os.Remove(status); err != nil {
		t.Fatal(err)
	}

	two := `{"schema_version": 4, "admin_user": "tester", "harness": "opencode", "repos": [], "limits": {},
  "extensions": {"claude-code": {}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
	if err := os.WriteFile(w.adminFile(), []byte(two), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("opencode", "Runs that name no harness use opencode. Run sudo abox harness default claude-code first, then remove opencode")
	planned("claude-code")

	if err := os.WriteFile(w.adminFile(), []byte(adminBefore), 0o600); err != nil {
		t.Fatal(err)
	}
	planned("opencode")
}
