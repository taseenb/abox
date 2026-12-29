package repos_test

import (
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
)

// On a terminal, set and remove not given the repository ask which, among the configured ones.
func TestSetAndRemoveAskWhichRepository(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	for _, slug := range []string{"o/r", "o/s"} {
		if code, _, errOut := w.run("repos", "add", slug, "--yes"); code != 0 {
			t.Fatalf("add %s: exit %d %s", slug, code, errOut)
		}
	}
	if code, _, errOut := w.run("repos", "set", "o/s", "--enabled", "false", "--max-parallel-runs", "2", "--yes"); code != 0 {
		t.Fatalf("set: exit %d %s", code, errOut)
	}
	w.reset(nil)
	items, err := repos.Configured(context.Background(), w.h.Env)
	if err != nil || len(items) != 2 || items[0].Name+" | "+items[0].Note != "o/r | base main · enabled" ||
		items[1].Name+" | "+items[1].Note != "o/s | base main · disabled · 2 runs at once" {
		t.Fatalf("%+v %v", items, err)
	}
	w.terminal("\r")
	code, out, errOut := w.runAs("repos", "set", "--base", "dev", "--yes")
	if code != 0 || !strings.HasSuffix(out, "updated o/r (base)\n") || !strings.Contains(screen(errOut), "Which repository?  o/r") {
		t.Errorf("set: exit %d %q %q", code, out, errOut)
	}
	w.terminal(down + "\r")
	code, out, errOut = w.runAs("repos", "remove", "--yes")
	if code != 0 || !strings.HasSuffix(out, "removed o/s\n") || !strings.Contains(screen(errOut), "Which repository?  o/s") {
		t.Errorf("remove: exit %d %q %q", code, out, errOut)
	}
	if code, out, _ := w.run("repos", "list", "--json"); code != 0 || !strings.HasPrefix(out, `{"repos":["o/r"],`) {
		t.Errorf("after: %q", out)
	}
	w.terminal("\x1b")
	if code, _, errOut := w.runAs("repos", "remove"); code != 130 || !strings.HasSuffix(errOut, "abox: cancelled\n") {
		t.Errorf("esc: exit %d %q", code, errOut)
	}
	if code, out, _ := w.run("repos", "list", "--json"); code != 0 || !strings.HasPrefix(out, `{"repos":["o/r"],`) {
		t.Errorf("after esc: %q", out)
	}
	if code, _, _ := w.run("repos", "remove", "o/r", "--yes"); code != 0 {
		t.Fatal(code)
	}
	w.terminal("\r")
	if code, _, errOut := w.runAs("repos", "remove"); code != 2 || !strings.Contains(errOut, "abox: no repository to choose from\n") {
		t.Errorf("none: exit %d %q", code, errOut)
	}
}

// Without a terminal (or with ABOX_NON_INTERACTIVE=1) they keep their usage errors, and change nothing.
func TestWithoutATerminalSetAndRemoveKeepTheirUsageErrors(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--yes"); code != 0 {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	before := mustRead(t, w.src)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"repos", "remove"}, "abox: repos remove needs one repository, OWNER/REPO\nusage: abox repos remove [options] [OWNER/REPO]\n"},
		{[]string{"repos", "set", "--base", "x"}, "abox: repos set needs one repository, OWNER/REPO\nusage: abox repos set [options] [OWNER/REPO]\n"},
		{[]string{"repos", "set"}, "abox: repos set needs one repository, OWNER/REPO\nusage: abox repos set [options] [OWNER/REPO]\n"},
		{[]string{"repos", "set", "o/r"}, "abox: repos set needs at least one setting to change. Run abox repos set --help to see them\nusage: abox repos set [options] [OWNER/REPO]\n"},
	} {
		for _, vars := range []map[string]string{nil, {"ABOX_NON_INTERACTIVE": "1"}} {
			w.reset(vars)
			if vars != nil {
				onTerminal(w.h, "\r")
			}
			if code, out, errOut := w.runAs(c.args...); code != 2 || out != "" || errOut != c.want {
				t.Errorf("%v %v: exit %d %q %q", c.args, vars, code, out, errOut)
			}
		}
	}
	if mustRead(t, w.src) != before {
		t.Error("a refusal changed the file")
	}
}

// repos set with no field on a terminal asks them in a form, each holding its current value: only those changed are set.
func TestSetAsksTheFieldsInAForm(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	if code, _, errOut := w.run("repos", "add", "o/r", "--setup", "npm ci", "--test", "npm test", "--yes"); code != 0 {
		t.Fatalf("add: exit %d %s", code, errOut)
	}
	// the fields: base, setup, test, enabled (n answers it), time limit, runs at once, then the harness and agentd's
	// five keys (left as they are: Enter on the last ends the form)
	w.terminal("\r\r\r" + "n" + "\r" + "2\r" + strings.Repeat("\r", 6))
	w.h.Prompt.Answers = []string{"y"} // Apply the plan? (the plan shown first)
	code, out, errOut := w.runAs("repos", "set", "o/r")
	if code != 0 || !strings.Contains(out, "differences to deploy") || !strings.HasSuffix(out, "updated o/r (enabled, max_parallel_runs)\n") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if got := entry(t, w, 0); got != `{"slug":"o/r","base":"main","setup":["npm ci"],"test":["npm test"],`+
		`"timeout_min":60,"enabled":false,"max_parallel_runs":2}` {
		t.Errorf("the entry: %s", got)
	}
	w.terminal(strings.Repeat("\r", 12))
	if code, out, _ := w.runAs("repos", "set", "o/r"); code != 0 || out != "nothing changed. o/r is as it was\n" {
		t.Errorf("unchanged: exit %d %q", code, out)
	}
	// a list of commands as one line: kept as it was, emptied, or replaced by the line typed; a limit emptied is none
	w.terminal("")
	asks := scriptAsks(t, asked{title: "o/r", answer: map[string]any{"Setup commands": "", "Test commands": "make ci && make lint",
		"Time limit of a run (minutes)": "90", "Runs at once": "", "Base branch": "dev"}})
	w.h.Prompt.Answers = []string{""} // Enter: yes
	code, out, errOut = w.runAs("repos", "set", "o/r")
	for _, f := range asks.fields["o/r"] {
		if f.Label == "Runs at once" && f.Placeholder != "default (1)" { // an empty limit is one run, not the box's limit
			t.Errorf("the empty limit reads %q", f.Placeholder)
		}
	}
	if code != 0 || !strings.HasSuffix(out, "updated o/r (base, setup, test, timeout_min, max_parallel_runs)\n") {
		t.Fatalf("exit %d %q %q", code, out, errOut)
	}
	if got := entry(t, w, 0); got != `{"slug":"o/r","base":"dev","setup":[],"test":["make ci && make lint"],`+
		`"timeout_min":90,"enabled":false}` {
		t.Errorf("the entry: %s", got)
	}
	f := asks.fields["o/r"]
	if len(f) != 12 || *f[0].TextInput != "dev" || f[5].Check("0") == nil || f[5].Check("") != nil || f[4].Check("") == nil {
		t.Errorf("the form: %+v", f)
	}
}

// entry: the admin's config's repository i, compact.
func entry(t *testing.T, w *world, i int) string {
	t.Helper()
	doc, err := box.ParseDoc([]byte(mustRead(t, w.src)))
	if err != nil {
		t.Fatal(err)
	}
	list, _ := box.FieldOf(doc, "repos").([]any)
	return strings.TrimSpace(string(box.FormatCompact(list[i])))
}
