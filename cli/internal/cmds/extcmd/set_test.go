package extcmd

import (
	"slices"
	"strings"
	"testing"
)

func memoryAdded(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	if code, out, errOut := w.run(nil, "ext", "add", "hindsight", "--set", "llm.provider=deepseek", "--set", "llm.model=deepseek-flash", "--yes"); code != 0 {
		t.Fatalf("add: %d %s %s", code, out, errOut)
	}
	w.applies = nil
	return w
}

func TestSetShowsTheChangeThenPlansAsksAndApplies(t *testing.T) {
	t.Parallel()
	w := memoryAdded(t)
	code, out, errOut := w.run(answers(""), "ext", "set", "hindsight", "ports.ui=8891", "llm.reasoning=high")
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	if !strings.HasPrefix(out, "hindsight.ports.ui: 9999 -> 8891\nhindsight.llm.reasoning: (unset) -> \"high\"\n") ||
		!strings.HasSuffix(out, "\n✓ Applied · nothing to restart\nset hindsight\n"+"Run sudo abox ext status hindsight to see its health\n") {
		t.Errorf("out %q", out)
	}
	if got := w.extensions(); !strings.Contains(got, `"ports":{"ui":8891}`) || !strings.Contains(got, `"reasoning":"high"`) ||
		!strings.Contains(got, `"model":"deepseek-flash"`) {
		t.Errorf("extensions %s", got)
	}
	if !slices.Equal(w.applies, []bool{true}) {
		t.Errorf("applies %v", w.applies)
	}
	before := w.read(w.src)
	if code, out, _ := w.run(answers("n"), "ext", "set", "hindsight", "ports.ui=8892"); code != 0 || !strings.Contains(out, "nothing was set. ") ||
		w.read(w.src) != before {
		t.Errorf("declined: %d %q", code, out)
	}
}

// --unset KEY gives an option its default again, through the same plan and apply as a set, beside a set; a required
// one is refused.
func TestSetUnsetGivesAnOptionItsDefault(t *testing.T) {
	t.Parallel()
	w := memoryAdded(t)
	if code, out, errOut := w.run(answers(""), "ext", "set", "hindsight", "ports.ui=8891", "llm.reasoning=high"); code != 0 {
		t.Fatalf("set: %d %s %s", code, out, errOut)
	}
	w.applies = nil
	code, out, errOut := w.run(answers(""), "ext", "set", "hindsight", "llm.reasoning=low", "--unset", "ports.ui")
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	if !strings.HasPrefix(out, "hindsight.llm.reasoning: \"high\" -> \"low\"\nhindsight.ports.ui: 8891 -> 9999 (its default)\n") {
		t.Errorf("out %q", out)
	}
	if got := w.extensions(); strings.Contains(got, `"ui"`) || !strings.Contains(got, `"reasoning":"low"`) ||
		!strings.Contains(got, `"model":"deepseek-flash"`) {
		t.Errorf("extensions %s", got)
	}
	if !slices.Equal(w.applies, []bool{true}) {
		t.Errorf("applies %v", w.applies)
	}
	before := w.read(w.src)
	for c, want := range map[string][]string{
		"hindsight has no option colour":    {"hindsight", "--unset", "colour"},
		"--unset takes an option's KEY":     {"hindsight", "--unset", "llm.model=x"},
		"llm.model: is required":            {"hindsight", "--unset", "llm.model"},
		"at least one KEY=VALUE or --unset": {"--unset", "llm.model"},
	} {
		if code, out, errOut := w.run(nil, append([]string{"ext", "set"}, want...)...); code != 2 || !strings.Contains(errOut, c) {
			t.Errorf("%v: %d %q %q", want, code, out, errOut)
		}
	}
	if w.read(w.src) != before {
		t.Errorf("a refusal changed the config")
	}
}

func TestSetRefusesWhatTheOptionsRulesDoNotTake(t *testing.T) {
	t.Parallel()
	w := memoryAdded(t)
	before := w.read(w.src)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"hindsight", "ports.ui=many"}, `"many" is not a number`},
		{[]string{"hindsight", "colour=red"}, "hindsight has no option colour"},
		{[]string{"hindsight", "llm.provider.name=x"}, "llm.provider is not an object"},
		{[]string{"hindsight", "llm=deepseek"}, `"deepseek" is not a JSON object`},
		{[]string{"hindsight", "llm.reasoning=extreme"}, "is not one of"},
		{[]string{"hindsight", "ports.ui=70000"}, "70000"},
		{[]string{"hindsight", "llm.base_url=https://me:hunter2@llm.example"}, "llm.base_url"},
		{[]string{"hindsight"}, "at least one KEY=VALUE or --unset KEY"},
		{[]string{"hindsight", "ports"}, `KEY=VALUE, not "ports"`},
		{[]string{"mise", "x=1"}, "mise is not in "},
		{[]string{"nope", "x=1"}, "there is no extension nope"},
	} {
		code, out, errOut := w.run(nil, append([]string{"ext", "set"}, c.args...)...)
		if code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: %d %q %q", c.args, code, out, errOut)
		}
		if strings.Contains(out+errOut, "hunter2") {
			t.Errorf("%v: the password was shown: %q %q", c.args, out, errOut)
		}
	}
	if w.read(w.src) != before || len(w.applies) != 0 {
		t.Errorf("a refusal changed the config or applied")
	}
}

// With no terminal the refusal names --yes.
func TestSetWithNoTerminalNamesYes(t *testing.T) {
	t.Parallel()
	w := memoryAdded(t)
	code, out, errOut := w.run(answers(), "ext", "set", "hindsight", "ports.ui=8891")
	if code == 0 || !strings.Contains(errOut, "no terminal to ask on") || !strings.Contains(errOut, "--yes") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
}
