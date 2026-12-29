package ops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Changes are staged in a private copy of ~/.abox/prompts (the plan names the admin's source); a request's name, stamp
// or text is never echoed.

func promptWorld(t *testing.T) *credWorld {
	t.Helper()
	w := newValuesWorld(t)
	w.promptDefaults()
	return w
}

func (w *credWorld) promptDefaults() {
	w.t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, p := range box.Prompts {
		data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(p.Default)))
		if err != nil {
			w.t.Fatal(err)
		}
		to := filepath.Join(w.d.P.Tree, filepath.FromSlash(p.Default))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(to, data, 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *credWorld) promptsSource() string {
	return filepath.Join(w.root, "home", "tester", ".abox", "prompts")
}

func (w *credWorld) promptFile(rel string) string {
	data, err := os.ReadFile(filepath.Join(w.promptsSource(), filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return string(data)
}

func (w *credWorld) readPrompt(name string) *PromptText {
	w.t.Helper()
	a, line := w.ask("prompts.read", `{"name":"`+name+`"}`)
	if !a.OK {
		w.t.Fatalf("prompts.read %s: %s", name, line)
	}
	return a.Result.(*PromptText)
}

func promptWrite(name, text, base string) string {
	return `{"name":"` + name + `","text":` + quoted(text) + `,"base":"` + base + `"}`
}

func TestThePromptsAreListedAndRead(t *testing.T) {
	t.Parallel()
	w := promptWorld(t)
	a, line := w.ask("prompts.list", `null`)
	l, _ := a.Result.(*adminfiles.ListPrompts)
	if !a.OK || len(l.Prompts) != 7 || l.Source != w.promptsSource() {
		t.Fatalf("%s", line)
	}
	for _, p := range l.Prompts {
		if p.State != box.PromptStateDefault {
			t.Errorf("%s is %s", p.Name, p.State)
		}
	}
	r := w.readPrompt("run/build")
	if r.Kind != box.PromptRun || r.State != box.PromptStateDefault || r.Yours != nil || r.Base != nil || r.Digest != "" ||
		r.FrontMatter != "" || !strings.Contains(r.Default, "{{ISSUE_JSON}}") {
		t.Errorf("run/build: %+v", r)
	}
	required := map[string]bool{}
	for _, p := range r.Placeholders {
		required[p.Name] = p.Required
	}
	if len(required) != 13 || !required["ISSUE_JSON"] || required["REPO"] || required["PROJECT"] {
		t.Errorf("the placeholders: %+v", r.Placeholders)
	}
	r = w.readPrompt("agent/reviewer")
	if r.Kind != box.PromptAgent || len(r.Placeholders) != 0 || !strings.HasPrefix(r.FrontMatter, "---\n") ||
		!strings.HasSuffix(r.FrontMatter, "---\n") || strings.HasPrefix(r.Default, "---") {
		t.Errorf("agent/reviewer: %+v", r)
	}
	for _, name := range []string{"run/nope", "../run/build", "agent/lead.md", "secretword"} {
		for _, op := range []string{"prompts.read", "prompts.backups"} {
			if a, line := w.ask(op, `{"name":"`+name+`"}`); a.OK || a.Error.Kind != KindBadRequest || strings.Contains(line, name) {
				t.Errorf("%s %s: %s", op, name, line)
			}
		}
	}
}

func TestAPromptIsWrittenResetRestoredAndKept(t *testing.T) {
	t.Parallel()
	w := promptWorld(t)
	f := (&fakeApply{restarted: []string{"abox-opencode.service", "abox-agentd.service"}}).on(w)
	def := w.readPrompt("agent/reviewer").Default
	text := def + "Also read the tests.\n"

	p := w.plan("prompts.write", strings.TrimSuffix(promptWrite("agent/reviewer", text, ""), "}")+`,"step":"plan"}`)
	if pp := p.Plan.Prompts; pp == nil || pp.Source != w.promptsSource() || len(pp.Changes) == 0 {
		t.Errorf("the plan's prompts: %+v", p.Plan.Prompts)
	}
	if _, err := os.Stat(w.promptsSource()); !os.IsNotExist(err) || len(f.sources) != 0 {
		t.Fatalf("the plan wrote")
	}
	if strings.Contains(p.Plan.Prompts.Source+strings.Join(p.Plan.Prompts.Changes[0].Diff, "\n"), "abox-prompts-plan") {
		t.Errorf("the plan names the staged copy")
	}
	_, applied := w.planThenApply("prompts.write", promptWrite("agent/reviewer", text, ""))
	if !applied.Applied || len(applied.Restarted) != 2 || f.expect == "" || f.sources[0] != w.adminFile() {
		t.Errorf("the apply: %+v (expect %q)", applied, f.expect)
	}
	if w.promptFile("agent/reviewer.md") != text || w.promptFile("base/agent/reviewer.md") != def {
		t.Fatalf("the override and its base")
	}
	if info, _ := os.Stat(filepath.Join(w.promptsSource(), "agent", "reviewer.md")); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	r := w.readPrompt("agent/reviewer")
	if r.State != box.PromptStateYours || r.Yours == nil || *r.Yours != text || r.Base == nil || *r.Base != def || len(r.Digest) != 64 {
		t.Fatalf("read after the write: %+v", r)
	}

	again := text + "And the docs.\n"
	for _, base := range []string{"", strings.Repeat("0", 64)} {
		if a, line := w.ask("prompts.write", strings.TrimSuffix(promptWrite("agent/reviewer", again, base), "}")+`,"step":"plan"}`); a.OK ||
			a.Error.Kind != KindConflict {
			t.Errorf("base %q: %s", base, line)
		}
	}
	p = w.plan("prompts.write", strings.TrimSuffix(promptWrite("agent/reviewer", again, r.Digest), "}")+`,"step":"plan"}`)
	if err := os.WriteFile(filepath.Join(w.promptsSource(), "base", "agent", "reviewer.md"), []byte("an old default\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, line := w.ask("prompts.write", strings.TrimSuffix(promptWrite("agent/reviewer", again, r.Digest), "}")+
		`,"step":"apply","digest":"`+p.Digest+`"}`); a.OK || a.Error.Kind != KindConflict || a.Error.Plan == nil || len(a.Error.Digest) != 64 {
		t.Errorf("a stale plan: %s", line)
	}
	if w.promptFile("agent/reviewer.md") != text {
		t.Errorf("a stale apply wrote")
	}
	if r = w.readPrompt("agent/reviewer"); r.State != box.PromptStateChanged {
		t.Fatalf("the base edited by hand: %s", r.State)
	}
	// what changed: the base against abox's current default; none while the default is the base
	if got := strings.Join(r.Changed, "\n"); !strings.Contains(got, "\n-an old default\n") || !strings.Contains(got, "\n+"+strings.Fields(def)[0]) {
		t.Errorf("what changed: %q", r.Changed)
	}
	if before := w.readPrompt("run/build"); before.Changed != nil {
		t.Errorf("a default's changes: %q", before.Changed)
	}

	if a, line := w.ask("prompts.keep", `{"name":"agent/reviewer"}`); !a.OK || !a.Result.(*ConfigApplied).Applied {
		t.Fatalf("keep: %s", line)
	}
	if w.promptFile("base/agent/reviewer.md") != def || w.promptFile("agent/reviewer.md") != text {
		t.Errorf("keep changed the text or not the base")
	}
	if r = w.readPrompt("agent/reviewer"); r.State != box.PromptStateYours || r.Changed != nil {
		t.Errorf("read after keep: %s %q", r.State, r.Changed)
	}
	if a, line := w.ask("prompts.keep", `{"name":"agent/reviewer"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("a second keep: %s", line)
	}
	if a, line := w.ask("prompts.keep", `{"name":"run/triage"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("keep of a default: %s", line)
	}

	w.planThenApply("prompts.reset", `{"name":"agent/reviewer"}`)
	if w.promptFile("agent/reviewer.md") != "" || w.promptFile("base/agent/reviewer.md") != "" {
		t.Errorf("reset left the override")
	}
	if a, line := w.ask("prompts.reset", `{"name":"agent/reviewer","step":"plan"}`); a.OK || a.Error.Kind != KindRefused {
		t.Errorf("a second reset: %s", line)
	}
	a, line := w.ask("prompts.backups", `{"name":"agent/reviewer"}`)
	bl, _ := a.Result.(*adminfiles.BackupList)
	if !a.OK || len(bl.Backups) == 0 || !bl.Backups[0].Base {
		t.Fatalf("backups: %s", line)
	}

	w.planThenApply("prompts.restore", `{"name":"agent/reviewer","stamp":"`+bl.Backups[0].Stamp+`"}`)
	if w.promptFile("agent/reviewer.md") != text || w.promptFile("base/agent/reviewer.md") != def {
		t.Errorf("restore")
	}
	for _, stamp := range []string{"secretword", "../x", ""} {
		if a, line := w.ask("prompts.restore", `{"name":"agent/reviewer","stamp":"`+stamp+`","step":"plan"}`); a.OK ||
			a.Error.Kind != KindBadRequest || (stamp != "" && strings.Contains(line, stamp)) {
			t.Errorf("stamp %q: %s", stamp, line)
		}
	}
	if a, line := w.ask("prompts.restore", `{"name":"agent/reviewer","stamp":"20200101T000000.000Z","step":"plan"}`); a.OK ||
		a.Error.Kind != KindRefused {
		t.Errorf("a stamp with no backup: %s", line)
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	all := strings.Join(steps, "\n")
	for _, want := range []string{
		"prompts.write ok added=1 name=agent/reviewer removed=0 step=plan",
		"prompts.write ok added=1 name=agent/reviewer removed=0 step=apply",
		"prompts.write refused name=agent/reviewer step=plan",
		"prompts.keep ok added=0 name=agent/reviewer removed=0",
		"prompts.reset ok added=0 name=agent/reviewer removed=1 step=apply",
		"prompts.restore ok added=1 name=agent/reviewer removed=0 stamp=" + bl.Backups[0].Stamp + " step=apply",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("the audit has no %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "Also read the tests") || strings.Contains(all, "secretword") {
		t.Errorf("the audit holds a text:\n%s", all)
	}
}

func TestARefusedPromptIsNotEchoed(t *testing.T) {
	t.Parallel()
	w := promptWorld(t)
	(&fakeApply{}).on(w)
	for name, text := range map[string]string{
		"agent/lead": "---\ndescription: secretword\n---\nYou lead.\n",
		"run/build":  "Build it, secretword, without the issue.\n",
	} {
		a, line := w.ask("prompts.write", strings.TrimSuffix(promptWrite(name, text, ""), "}")+`,"step":"plan"}`)
		pl, _ := a.Result.(*Planned)
		if !a.OK || pl.Plan.Valid || pl.Digest != "" || len(pl.Plan.Problems) == 0 || strings.Contains(line, "secretword") {
			t.Errorf("%s: %s", name, line)
		}
	}
	for args, kind := range map[string]Kind{
		`{"name":"run/build","step":"plan"}`:                                                                   KindBadRequest,
		`{"name":"run/build","text":"x","step":"apply"}`:                                                       KindBadRequest,
		`{"name":"run/build","text":"x","step":"later"}`:                                                       KindBadRequest,
		`{"name":"run/build","text":"x","step":"plan","digest":"` + strings.Repeat("0", 64) + `"}`:             KindBadRequest,
		`{"name":"run/build","text":"x","step":"apply","digest":"` + strings.Repeat("0", 64) + `"}`:            KindRefused,
		`{"name":"run/build","text":` + quoted(strings.Repeat("x", box.PromptFileLimit+1)) + `,"step":"plan"}`: KindBadRequest,
		`{"name":"run/build","text":"x","step":"plan","extra":1}`:                                              KindBadRequest,
	} {
		if a, line := w.ask("prompts.write", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%.80s: %s", args, line)
		}
	}
	if _, err := os.Stat(w.promptsSource()); !os.IsNotExist(err) {
		t.Errorf("a refused write wrote")
	}
}

func TestAPromptIsPutBackWhenTheApplyNeverStarted(t *testing.T) {
	t.Parallel()
	w := promptWorld(t)
	f := (&fakeApply{err: errors.New("the steps failed")}).on(w)
	def := w.readPrompt("run/build").Default
	text := def + "Run the linter.\n"
	p := w.plan("prompts.write", strings.TrimSuffix(promptWrite("run/build", text, ""), "}")+`,"step":"plan"}`)
	if a, line := w.ask("prompts.write", strings.TrimSuffix(promptWrite("run/build", text, ""), "}")+
		`,"step":"apply","digest":"`+p.Digest+`"}`); a.OK || a.Error.Kind != KindFailed {
		t.Fatalf("%s", line)
	}
	if w.promptFile("run/build.md") != "" || w.promptFile("base/run/build.md") != "" {
		t.Errorf("the prompt was not put back")
	}

	f.err, f.sources = nil, nil
	path := adminfiles.LockPath(filepath.Join(w.root, "home", "tester"), adminfiles.PromptLockID("run/build"))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	other, held, err := sys.TryLock(path)
	if err != nil || !held {
		t.Fatal(err)
	}
	defer other.Release()
	_ = other.Record([]byte(`{"user":"tester","pid":4242,"since":"2026-11-10 11:00:00 UTC"}`))
	p = w.plan("prompts.write", strings.TrimSuffix(promptWrite("run/build", text, ""), "}")+`,"step":"plan"}`)
	a, line := w.ask("prompts.write", strings.TrimSuffix(promptWrite("run/build", text, ""), "}")+`,"step":"apply","digest":"`+p.Digest+`"}`)
	if a.OK || a.Error.Kind != KindConflict || !strings.Contains(a.Error.Detail, "being edited in a terminal by tester") {
		t.Errorf("%s", line)
	}
	if w.promptFile("run/build.md") != "" || len(f.sources) != 0 {
		t.Error("written")
	}
}

func TestThePromptWritesAreSensitive(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"prompts.write", "prompts.reset", "prompts.restore", "prompts.keep"} {
		op := Must(name)
		if !op.Write || !op.Root || !op.Sensitive || op.AuditArgs == nil {
			t.Errorf("%s: %+v", name, op)
		}
	}
	for _, name := range []string{"prompts.list", "prompts.read", "prompts.backups"} {
		if op := Must(name); op.Write || op.Sensitive || !op.Root {
			t.Errorf("%s: %+v", name, op)
		}
	}
}
