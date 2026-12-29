package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's admin tree is staged in a private copy (the plan names the admin's source, never the copy).

const pieceText = "---\ndescription: Review a change before it is pushed.\n---\n\nRead the diff.\n"

func (w *credWorld) source() string {
	return filepath.Join(w.root, "home", "tester", ".abox", "opencode")
}

func (w *credWorld) layerFile(rel string) string {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.source(), filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return string(data)
}

func (w *credWorld) writeLayer(rel, text string) {
	w.t.Helper()
	file := filepath.Join(w.source(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func pieceArgs(kind, name, text string) string {
	return `{"kind":"` + kind + `","name":"` + name + `","text":` + quoted(text) + `}`
}

// realDigest is the digest config sync's Expect is checked against, with the admin's files as they are.
func (w *credWorld) realDigest() string {
	w.t.Helper()
	b, source, err := planBox(context.Background(), w.d)
	if err != nil {
		w.t.Fatalf("plan: %v", err)
	}
	return b.PlanFor(source).Digest
}

func TestTheOpenCodePiecesAreWrittenAndRemoved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)

	a, line := w.ask("harness.files_list", `null`)
	l, _ := a.Result.(*adminfiles.AdminFiles)
	if !a.OK || l.Source != w.source() || len(l.Problems) != 0 {
		t.Fatalf("%s", line)
	}
	for _, p := range l.Pieces {
		if p.Origin == "you" {
			t.Errorf("a piece of yours already: %+v", p)
		}
	}
	a, line = w.ask("harness.files_read", `{"kind":"command","name":"review"}`)
	if r, _ := a.Result.(*PieceText); !a.OK || r.Exists || r.Bytes != 0 || !strings.HasPrefix(r.Text, "---\ndescription: What /review does") ||
		r.Path != filepath.Join(w.source(), "commands", "review.md") {
		t.Errorf("a command not there yet: %s", line)
	}

	p := w.plan("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", pieceText), "}")+`,"step":"plan"}`)
	if c := p.Plan.Admin; c == nil || c.Source != w.source() || len(c.Changes) != 1 || c.Changes[0] != (apply.PlanLayerChange{Op: "+", Kind: "command", Name: "review"}) {
		t.Errorf("the plan's admin files: %+v", p.Plan.Admin)
	}
	if _, err := os.Stat(w.source()); !os.IsNotExist(err) || len(f.sources) != 0 {
		t.Fatalf("the plan wrote")
	}
	if data, _ := json.Marshal(p); strings.Contains(string(data), "abox-layera-plan") {
		t.Errorf("the plan names the staged copy: %s", data)
	}
	w.planThenApply("harness.files_write", pieceArgs("command", "review", pieceText))
	if got := w.layerFile("commands/review.md"); got != pieceText {
		t.Fatalf("the command: %q", got)
	}
	if info, _ := os.Stat(filepath.Join(w.source(), "commands", "review.md")); info.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", info.Mode())
	}
	if f.expect == "" || f.expect != w.realDigest() || f.sources[0] != w.adminFile() {
		t.Errorf("the apply follows %q, config sync would find %q", f.expect, w.realDigest())
	}
	a, line = w.ask("harness.files_list", `null`)
	found := false
	for _, p := range a.Result.(*adminfiles.AdminFiles).Pieces {
		found = found || p == apply.AdminRow{Kind: "command", Name: "review", Origin: "you", State: "not applied (new)"}
	}
	if !found {
		t.Errorf("the list: %s", line)
	}
	if a, line := w.ask("harness.files_read", `{"kind":"command","name":"review"}`); !a.OK || !a.Result.(*PieceText).Exists ||
		a.Result.(*PieceText).Text != pieceText || a.Result.(*PieceText).Bytes != len(pieceText) {
		t.Errorf("read: %s", line)
	}

	a, line = w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("agent", "helper", "no front matter\n"), "}")+`,"step":"plan"}`)
	if pl, _ := a.Result.(*Planned); !a.OK || pl.Plan.Valid || pl.Digest != "" || len(pl.Plan.Problems) == 0 ||
		!strings.Contains(pl.Plan.Problems[0].Path+pl.Plan.Problems[0].Message, w.source()) || strings.Contains(line, "abox-layera-plan") {
		t.Errorf("an agent without front matter: %s", line)
	}

	// the settings: config has no name
	w.planThenApply("harness.files_write", `{"kind":"config","text":"{\"mcp\": {}}\n"}`)
	if got := w.layerFile("opencode.jsonc"); got != "{\"mcp\": {}}\n" {
		t.Errorf("opencode.jsonc: %q", got)
	}

	for args, kind := range map[string]Kind{
		`{"kind":"nope","name":"x","text":"","step":"plan"}`:                                                      KindBadRequest,
		`{"kind":"agent","name":"lead","text":"x","step":"plan"}`:                                                 KindBadRequest,
		`{"kind":"agent","name":"Bad Name","text":"x","step":"plan"}`:                                             KindBadRequest,
		`{"kind":"config","name":"x","text":"{}","step":"plan"}`:                                                  KindBadRequest,
		`{"kind":"agent","name":"helper","step":"plan"}`:                                                          KindBadRequest,
		`{"kind":"agent","name":"helper","text":"x","step":"apply"}`:                                              KindBadRequest,
		`{"kind":"agent","name":"helper","text":"x","step":"later"}`:                                              KindBadRequest,
		`{"kind":"command","name":"review","text":"x","step":"apply","digest":"` + strings.Repeat("0", 64) + `"}`: KindRefused,
	} {
		if a, line := w.ask("harness.files_write", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}
	for _, name := range []string{"..", "../review", "a/b", ".hidden", "review/../../x"} {
		for op, args := range map[string]string{
			"harness.files_read":   `{"kind":"command","name":"` + name + `"}`,
			"harness.files_remove": `{"kind":"command","name":"` + name + `","step":"plan"}`,
			"harness.files_write":  `{"kind":"command","name":"` + name + `","text":"x","step":"plan"}`,
		} {
			if a, line := w.ask(op, args); a.OK || a.Error.Kind != KindBadRequest {
				t.Errorf("%s %q: %s", op, name, line)
			}
		}
	}
	text := strings.Replace(pieceText, "Read the diff.", "Read the diff twice.", 1)
	if a, line := w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", text), "}")+`,"step":"apply","digest":"`+
		strings.Repeat("0", 64)+`"}`); a.OK || a.Error.Kind != KindConflict || a.Error.Plan == nil || len(a.Error.Digest) != 64 {
		t.Errorf("a stale digest: %s", line)
	}

	if a, line := w.ask("harness.files_remove", `{"kind":"command","name":"nope","step":"plan"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("removing what is not there: %s", line)
	}
	w.planThenApply("harness.files_remove", `{"kind":"command","name":"review"}`)
	if _, err := os.Stat(filepath.Join(w.source(), "commands", "review.md")); !os.IsNotExist(err) {
		t.Errorf("the command stays: %v", err)
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	all := strings.Join(steps, "\n")
	for _, want := range []string{"harness.files_write ok bytes=" + strconv.Itoa(len(pieceText)) + " kind=command name=review step=apply",
		"harness.files_remove ok kind=command name=review step=apply",
		"harness.files_remove refused kind=command name=nope step=plan"} {
		if !strings.Contains(all, want) {
			t.Errorf("the audit has no %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "Read the diff") {
		t.Errorf("the audit holds a text:\n%s", all)
	}
}

func TestAPieceIsPutBackWhenTheApplyNeverStarted(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.writeLayer("agents/helper.md", "---\ndescription: Helps.\nmode: subagent\n---\n\nYou help.\n")
	f := (&fakeApply{err: errors.New("the steps failed")}).on(w)

	p := w.plan("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", pieceText), "}")+`,"step":"plan"}`)
	if a, line := w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", pieceText), "}")+
		`,"step":"apply","digest":"`+p.Digest+`"}`); a.OK || a.Error.Kind != KindFailed {
		t.Fatalf("%s", line)
	}
	if _, err := os.Stat(filepath.Join(w.source(), "commands")); !os.IsNotExist(err) || len(f.sources) != 1 {
		t.Errorf("the new command stays: %v", err)
	}

	changed := "---\ndescription: Helps more.\nmode: subagent\n---\n\nYou help.\n"
	p = w.plan("harness.files_write", strings.TrimSuffix(pieceArgs("agent", "helper", changed), "}")+`,"step":"plan"}`)
	if a, _ := w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("agent", "helper", changed), "}")+
		`,"step":"apply","digest":"`+p.Digest+`"}`); a.OK {
		t.Fatal("applied")
	}
	if got := w.layerFile("agents/helper.md"); !strings.Contains(got, "description: Helps.\n") {
		t.Errorf("the agent: %q", got)
	}

	p = w.plan("harness.files_remove", `{"kind":"agent","name":"helper","step":"plan"}`)
	if a, _ := w.ask("harness.files_remove", `{"kind":"agent","name":"helper","step":"apply","digest":"`+p.Digest+`"}`); a.OK {
		t.Fatal("applied")
	}
	if got := w.layerFile("agents/helper.md"); !strings.Contains(got, "description: Helps.\n") {
		t.Errorf("the removed agent: %q", got)
	}
}

func TestAPluginIsCheckedAtItsPlan(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	checked := 0
	w.h.Runner.On("env").Responds(func(c sys.Cmd) sys.Result {
		if !strings.Contains(strings.Join(c.Args, " "), "node --check") {
			return sys.Result{}
		}
		checked++
		data, _ := os.ReadFile(c.Args[len(c.Args)-1])
		if strings.Contains(string(data), "{{") {
			return sys.Result{ExitCode: 1, Stderr: []byte("notify.js:1\nSyntaxError: Unexpected token '{'\n")}
		}
		return sys.Result{}
	})
	a, line := w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("plugin", "notify", "export default {{\n"), "}")+`,"step":"plan"}`)
	pl, _ := a.Result.(*Planned)
	if !a.OK || pl.Plan.Valid || pl.Digest != "" || checked != 1 {
		t.Fatalf("a plugin that does not parse: %s", line)
	}
	if pr := pl.Plan.Problems[len(pl.Plan.Problems)-1]; pr.Path != filepath.Join(w.source(), "plugins", "notify.js") ||
		!strings.Contains(pr.Message, "node --check failed") || !strings.Contains(pr.Message, "SyntaxError") {
		t.Errorf("the problem: %+v", pr)
	}
	w.planThenApply("harness.files_write", pieceArgs("plugin", "notify", "export default {}\n"))
	if w.layerFile("plugins/notify.js") != "export default {}\n" {
		t.Error("the plugin was not written")
	}
	// a .ts plugin is not checked (OpenCode alone loads it); its name says which file
	before := checked
	w.planThenApply("harness.files_write", pieceArgs("plugin", "typed.ts", "export default {}\n"))
	if w.layerFile("plugins/typed.ts") == "" || checked != before {
		t.Errorf("the .ts plugin: %d checks", checked-before)
	}
	if a, line := w.ask("harness.files_read", `{"kind":"plugin","name":"typed"}`); !a.OK || !strings.HasSuffix(a.Result.(*PieceText).Path, "typed.ts") {
		t.Errorf("read: %s", line)
	}
}

func TestATerminalsEditOfThePieceRefusesTheApply(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	path := adminfiles.LockPath(filepath.Join(w.root, "home", "tester"), "opencode-command-review")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	other, held, err := sys.TryLock(path)
	if err != nil || !held {
		t.Fatal(err)
	}
	defer other.Release()
	_ = other.Record([]byte(`{"user":"tester","pid":4242,"since":"2026-11-10 11:00:00 UTC"}`))
	p := w.plan("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", pieceText), "}")+`,"step":"plan"}`)
	a, line := w.ask("harness.files_write", strings.TrimSuffix(pieceArgs("command", "review", pieceText), "}")+`,"step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || !strings.Contains(a.Error.Detail, "being edited in a terminal by tester") {
		t.Errorf("%s", line)
	}
	if w.layerFile("commands/review.md") != "" || len(f.sources) != 0 {
		t.Error("written")
	}
}

// The admin files have no skills kind; a skill piece is refused with a hint naming abox skills.
func TestASkillPieceIsRefusedNamingAboxSkills(t *testing.T) {
	t.Parallel()
	d := newValuesWorld(t).d
	for _, c := range []struct {
		op   string
		args any
	}{
		{"harness.files_read", PieceArgs{Kind: "skill", Name: "review"}},
		{"harness.files_write", PieceWriteArgs{Kind: "skill", Name: "review", Text: new(string), Step: StepPlan}},
		{"harness.files_remove", PieceRemoveArgs{Kind: "skill", Name: "review", Step: StepPlan}},
	} {
		_, err := Do(context.Background(), d, Must(c.op), c.args)
		if KindOf(err) != KindRefused || !strings.Contains(err.Error(), "abox skills") {
			t.Errorf("%s of a skill: %v", c.op, err)
		}
	}
}
