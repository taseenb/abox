package creds

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	core "github.com/taseenb/abox/cli/internal/creds"
	"github.com/taseenb/abox/cli/internal/render"
)

// model set says each change and the apply in a line; -v says every line; a failure says the error, then the details
// held back.
func TestModelSetSaysEachChangeInALine(t *testing.T) {
	w := modelBox(t)
	key := w.write("k.env", "provider_deepseek="+fixtureKey+"\n")
	code, out, errOut := w.run("model", "set", "small", "deepseek/deepseek-flash", "--no-test", "--secret-file", key)
	if want := "✓ small → deepseek/deepseek-flash  $0.15 in / $0.6 out per 1M\n✓ deepseek's key sealed, not tested\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}

	w = modelBox(t)
	key = w.write("k.env", "provider_deepseek="+fixtureKey+"\n")
	code, out, errOut = w.run("model", "set", "small", "deepseek/deepseek-flash", "--no-test", "-v", "--secret-file", key)
	if code != 0 || strings.Contains(out, "✓") || !strings.Contains(out, "extensions.opencode.models.small = deepseek/deepseek-flash\n") ||
		!strings.Contains(out, "   provider deepseek: key sealed (provider_deepseek)\n") || !strings.Contains(errOut, "abox: warning: no model is configured") {
		t.Errorf("-v: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}

	code, out, errOut = w.run("model", "set", "default", "deepseek/nope")
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "abox: model nope was not found for provider deepseek") ||
		!strings.Contains(errOut, "\nDetails:\nabox: warning: no model is configured") {
		t.Errorf("a refused model: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}

	// this box's apply fails (its fake runner runs no extension): the failed step, then the details
	code, out, errOut = w.run("model", "set", "small", "--clear")
	if code != 0 || out != "✓ small cleared · session titles use the default model\n✗ The configuration was not applied\n" ||
		!strings.Contains(errOut, "config sync failed") || !strings.Contains(errOut, "\nDetails:\n") ||
		!strings.Contains(errOut, "extensions.opencode.models.small = (cleared)\n") {
		t.Errorf("a failed apply: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	w.swept(out, errOut)
}

// model list asks the harness under a spinner: relayed to a client's terminal, none for a pipe.
func TestModelListWaitsUnderASpinner(t *testing.T) {
	w := modelBox(t)
	code, out, errOut := w.run("--client-term", "model", "list", "--json", "--search", "flash")
	if code != 0 || !json.Valid([]byte(out)) || !strings.HasPrefix(errOut, "\x1eabox-progress start Asking the harness for its models\n") ||
		!strings.HasSuffix(errOut, "\x1eabox-progress stop\n") {
		t.Errorf("for a client: exit %d\nstdout %.200q\nstderr %q", code, out, errOut)
	}
	code, out, errOut = w.run("model", "list", "--search", "flash")
	if code != 0 || strings.Contains(errOut, "\x1e") || !strings.HasPrefix(out, "MODEL ") || !strings.Contains(out, "\ndeepseek/deepseek-flash ") {
		t.Errorf("here: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
}

// model show's table says a model's key as status does: sealed, the harness's sign-in, or MISSING with its login.
func TestModelShowSaysTheSignIn(t *testing.T) {
	s := ModelShow{&core.ModelShow{HasDefault: true, Models: []core.Model{
		{Kind: "default", Ref: "anthropic/claude-sonnet-5-5", SignIn: true, Price: "$3 in / $15 out per 1M tokens", Context: 1000000,
			Variants: []string{"none", "low", "high", "max"}},
		{Kind: "role lead", Ref: "deepseek/deepseek-flash", Price: "$0.15 in / $0.6 out per 1M tokens",
			Notes: []string{"warning: deepseek/deepseek-flash reports no tool use. The agents depend on tools and may not work with it."}},
	}}}
	var b bytes.Buffer
	s.Human(&b, nil)
	want := "ROLE     MODEL                        KEY      $ IN/OUT  CONTEXT  VARIANTS\n" +
		"default  anthropic/claude-sonnet-5-5  sign-in      3/15  1M       none, low, high, max\n" +
		"lead     deepseek/deepseek-flash      MISSING  0.15/0.6\n" +
		"! deepseek/deepseek-flash reports no tool use. The agents depend on tools and may not work with it.\n" +
		"! deepseek has no key for lead. Run sudo abox provider login deepseek\n" +
		"No small model: session titles use the default model.\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	s.Human(&b, &render.Renderer{Width: 60})
	for _, l := range strings.Split(strings.SplitN(b.String(), "\n!", 2)[0], "\n") {
		if ansi.StringWidth(l) > 60 {
			t.Errorf("wider than 60: %q", l)
		}
	}
	if strings.Contains(b.String(), "VARIANTS") || !strings.Contains(b.String(), "sign-in") {
		t.Errorf("at 60 columns:\n%s", b.String())
	}
}
