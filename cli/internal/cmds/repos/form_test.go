package repos_test

import (
	"slices"
	"strings"
	"testing"
)

// repos set's form holds the harness and agentd's five keys, each showing its current value: a key changed is written,
// "default" removes it, and a key left as it was writes nothing.
func TestSetsFormHoldsTheHarnessAndTheFiveKeys(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	form := func(answer map[string]any) (*questions, int, string, string) {
		t.Helper()
		w.terminal("")
		asks := scriptAsks(t, asked{title: "o/r", answer: answer})
		w.h.Prompt.Answers = []string{""} // Apply the plan? Enter: yes
		code, out, errOut := w.runAs("repos", "set", "o/r")
		return asks, code, out, errOut
	}
	asks, code, out, errOut := form(map[string]any{"Harness": "opencode", "Hint on new issues": "false", "Plan first": "true",
		"Keep the plan": "false", "Plan folder": "docs/plans", "Hand off at (tokens)": "400000"})
	if code != 0 || !strings.HasSuffix(out, "updated o/r (harness, new_thread_hint, plan_first, keep_plan, plan_folder, handoff_tokens)\n") {
		t.Fatalf("set: exit %d %q %q", code, out, errOut)
	}
	if got := entry(t, w, 0); got != `{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":60,"enabled":true,"harness":"opencode","new_thread_hint":false,`+
		`"plan_first":true,"keep_plan":false,"plan_folder":"docs/plans","handoff_tokens":400000}` {
		t.Errorf("the entry: %s", got)
	}
	f := asks.fields["o/r"]
	at := func(label string) int { return slicesIndex(f, label) }
	if len(f) != 12 || !slices.Equal(f[at("Harness")].Options, []string{"default", "opencode"}) ||
		!slices.Equal(f[at("Plan first")].Options, []string{"true", "false", "default"}) {
		t.Errorf("the form: %+v", f)
	}
	folder, tokens := f[at("Plan folder")].Check, f[at("Hand off at (tokens)")].Check
	if folder("../out") == nil || folder("default") != nil || folder("") != nil || tokens("5") == nil || tokens("lots") == nil ||
		tokens("default") != nil || tokens("") != nil {
		t.Error("the folder's and the tokens' checks")
	}

	// each field shows the current value; left as they are, nothing is written
	before := mustRead(t, w.src)
	asks, code, out, _ = form(nil)
	w.h.Prompt.Answers = nil
	if code != 0 || out != "nothing changed. o/r is as it was\n" || mustRead(t, w.src) != before {
		t.Errorf("unchanged: exit %d %q", code, out)
	}
	shown := map[string]string{}
	for _, x := range asks.fields["o/r"] {
		switch {
		case x.Radio != nil:
			shown[x.Label] = *x.Radio
		case x.TextInput != nil:
			shown[x.Label] = *x.TextInput
		}
	}
	for label, want := range map[string]string{"Harness": "opencode", "Hint on new issues": "false", "Plan first": "true",
		"Keep the plan": "false", "Plan folder": "docs/plans", "Hand off at (tokens)": "400000"} {
		if shown[label] != want {
			t.Errorf("%s shows %q, not %q", label, shown[label], want)
		}
	}

	// default (or an emptied text) removes each key
	_, code, out, errOut = form(map[string]any{"Harness": "default", "Hint on new issues": "default", "Plan first": "default",
		"Keep the plan": "default", "Plan folder": "default", "Hand off at (tokens)": ""})
	if code != 0 || !strings.HasSuffix(out, "updated o/r (harness, new_thread_hint, plan_first, keep_plan, plan_folder, handoff_tokens)\n") {
		t.Fatalf("default: exit %d %q %q", code, out, errOut)
	}
	if got := entry(t, w, 0); got != `{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":60,"enabled":true}` {
		t.Errorf("the entry after default: %s", got)
	}
}

// A project's member: setting a key whose project value wins (plan_first, handoff_tokens, when the project has one)
// warns, from the flags and from the form; a key the project does not set, or one it never overrides, does not.
func TestSetWarnsOfTheKeysItsProjectWins(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	for _, slug := range []string{"o/r", "o/s"} {
		if code, _, errOut := w.run("repos", "add", slug, "--yes"); code != 0 {
			t.Fatalf("add %s: exit %d %s", slug, code, errOut)
		}
	}
	projects := strings.Replace(mustRead(t, w.src), `"extensions": {`, `"projects": [`+
		`{"name": "shop", "repos": ["o/r"], "plan_first": false, "handoff_tokens": 500000}, `+
		`{"name": "tools", "repos": ["o/s"]}], "extensions": {`, 1)
	w.write(w.src, []byte(projects), 0o600)
	const planFirst = "abox: warning: o/r is in the project shop, whose plan_first (false) wins over its own on the project's tasks.\n"
	const handoff = "abox: warning: o/r is in the project shop, whose handoff_tokens (500000) wins over its own on the project's tasks.\n"
	code, _, errOut := w.run("repos", "set", "o/r", "--plan-first", "true", "--handoff-tokens", "400000", "--yes")
	if code != 0 || !strings.Contains(errOut, planFirst) || !strings.Contains(errOut, handoff) {
		t.Errorf("the flags: exit %d %q", code, errOut)
	}
	for _, args := range [][]string{
		{"o/r", "--keep-plan", "false", "--new-thread-hint", "false", "--plan-folder", "docs", "--harness", "opencode"},
		{"o/r", "--plan-first", "default", "--handoff-tokens", "default"},
		{"o/s", "--plan-first", "true", "--handoff-tokens", "400000"},
	} {
		code, _, errOut := w.run(append(append([]string{"repos", "set"}, args...), "--yes")...)
		if code != 0 || strings.Contains(errOut, "is in the project") {
			t.Errorf("%v: exit %d %q", args, code, errOut)
		}
	}
	w.terminal("")
	scriptAsks(t, asked{title: "o/r", answer: map[string]any{"Plan first": "true", "Hand off at (tokens)": "300000"}})
	w.h.Prompt.Answers = []string{""}
	code, _, errOut = w.runAs("repos", "set", "o/r")
	if code != 0 || !strings.Contains(errOut, planFirst) || !strings.Contains(errOut, handoff) {
		t.Errorf("the form: exit %d %q", code, errOut)
	}
}
