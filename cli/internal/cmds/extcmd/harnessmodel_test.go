package extcmd

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// besideWorld: newWorld (OpenCode the harness) with an anthropic key sealed, which Claude's plan needs.
func besideWorld(t *testing.T) *world {
	w := newWorld(t)
	w.write(filepath.Join(w.root, "etc", "credstore.encrypted", box.CredentialFile("provider_anthropic")), "sealed")
	return w
}

// A harness added beside another is asked its default model on a terminal (an empty answer adds it with none); --model
// sets it unasked; the default stays the root harness. --model is refused for an outside tree and when it is no model
// reference, and a first harness, or one added with --yes, is never asked.
func TestAHarnessBesideAnotherIsAskedItsModel(t *testing.T) {
	t.Parallel()
	const question = "Claude's default model, provider/model (empty: none for now): "
	onTerminal := func(a ...string) func(h *clitest.Harness) {
		return func(h *clitest.Harness) {
			h.Prompt.Answers = a
			h.Env.InTTY, h.Env.ErrTTY = true, true
		}
	}
	w := besideWorld(t)
	code, out, errOut := w.run(onTerminal("anthropic/claude-sonnet-5-5", ""), "ext", "add", "claude-code")
	if code != 0 || len(w.h.Prompt.Questions) == 0 || w.h.Prompt.Questions[0] != question {
		t.Fatalf("exit %d, questions %q: %s\n%s", code, w.h.Prompt.Questions, errOut, out)
	}
	if got := w.extensions(); !strings.Contains(got, `"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}`) ||
		!strings.Contains(w.read(w.src), `"harness": "opencode"`) {
		t.Errorf("extensions %s\n%s", got, w.read(w.src))
	}

	w = besideWorld(t)
	if code, out, errOut := w.run(onTerminal("", ""), "ext", "add", "claude-code"); code != 0 ||
		!slices.Contains(w.h.Prompt.Questions, question) || strings.Contains(w.extensions(), `"claude-code":{"models"`) {
		t.Errorf("no model: exit %d, questions %q, extensions %s: %s\n%s", code, w.h.Prompt.Questions, w.extensions(), errOut, out)
	}

	w = besideWorld(t)
	if code, _, errOut := w.run(onTerminal(""), "ext", "add", "claude-code", "--model", "anthropic/claude-opus-5-5"); code != 0 ||
		slices.Contains(w.h.Prompt.Questions, question) || !strings.Contains(w.extensions(), `"claude-code":{"models":{"default":"anthropic/claude-opus-5-5"}}`) {
		t.Errorf("--model: exit %d, questions %q, extensions %s: %s", code, w.h.Prompt.Questions, w.extensions(), errOut)
	}
	if code, _, _ := w.run(onTerminal(), "ext", "add", "mise", "--yes"); code != 0 || len(w.h.Prompt.Questions) != 0 {
		t.Errorf("no harness: exit %d, questions %q", code, w.h.Prompt.Questions)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"ext", "add", "claude-code", "--model", "sonnet"}, "--model is provider/model or provider/model#variant"},
		{[]string{"ext", "add", "--from", "/x", "--model", "anthropic/x"}, "--model is for a harness added by its id"},
		{[]string{"ext", "add", "mise", "--model", "anthropic/x", "--yes"}, "model is for a harness (claude-code or opencode), and mise is not one"},
	} {
		if code, _, errOut := w.run(nil, c.args...); code == 0 || !strings.Contains(errOut, c.want) {
			t.Errorf("%q: exit %d: %s", c.args, code, errOut)
		}
	}
}

// A client forwards --model to the box's own ext add.
func TestAClientForwardsTheModel(t *testing.T) {
	t.Parallel()
	r := &addRequest{model: "anthropic/claude-sonnet-5-5", yes: true}
	if got := strings.Join(r.words("claude-code"), " "); got != "claude-code --model anthropic/claude-sonnet-5-5 --yes" {
		t.Errorf("%q", got)
	}
}

// The model a harness gets at its add is checked on that harness's own catalog, as the install's question checks it: an
// answer it lacks is said and asked again (three times at most, then none); --model it lacks is added with a warning
// that names how to set another.
func TestAHarnessModelIsCheckedOnItsCatalog(t *testing.T) {
	const question = "Claude's default model, provider/model (empty: none for now): "
	saved := modelMissing
	t.Cleanup(func() { modelMissing = saved })
	modelMissing = func(_ context.Context, _ *cli.Env, id, ref string) string {
		if id == "claude-code" && ref == "anthropic/claude-nope" {
			return "model claude-nope was not found for provider anthropic (some of its models: claude-sonnet-5-5)"
		}
		return ""
	}
	onTerminal := func(a ...string) func(h *clitest.Harness) {
		return func(h *clitest.Harness) {
			h.Prompt.Answers = a
			h.Env.InTTY, h.Env.ErrTTY = true, true
		}
	}
	w := besideWorld(t)
	code, out, errOut := w.run(onTerminal("anthropic/claude-nope", "anthropic/claude-sonnet-5-5", ""), "ext", "add", "claude-code")
	if code != 0 || len(w.h.Prompt.Questions) < 2 || w.h.Prompt.Questions[1] != question ||
		!strings.Contains(errOut, "model claude-nope was not found for provider anthropic") ||
		!strings.Contains(w.extensions(), `"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}`) {
		t.Fatalf("exit %d, questions %q, extensions %s: %s\n%s", code, w.h.Prompt.Questions, w.extensions(), errOut, out)
	}

	w = besideWorld(t)
	code, out, errOut = w.run(onTerminal("anthropic/claude-nope", "anthropic/claude-nope", "anthropic/claude-nope", ""), "ext", "add", "claude-code")
	if code != 0 || strings.Contains(w.extensions(), `"claude-code":{"models"`) || strings.Count(errOut, "was not found") != 3 {
		t.Errorf("three misses: exit %d, questions %q, extensions %s: %s\n%s", code, w.h.Prompt.Questions, w.extensions(), errOut, out)
	}

	w = besideWorld(t)
	code, out, errOut = w.run(nil, "ext", "add", "claude-code", "--model", "anthropic/claude-nope", "--yes")
	if code != 0 || !strings.Contains(w.extensions(), `"claude-code":{"models":{"default":"anthropic/claude-nope"}}`) ||
		!strings.Contains(errOut, "abox: warning: model claude-nope was not found for provider anthropic") ||
		!strings.Contains(errOut, "sudo abox model set --harness claude-code default PROVIDER/MODEL") {
		t.Errorf("--model: exit %d, extensions %s: %s\n%s", code, w.extensions(), errOut, out)
	}

	// --set models.default=REF is checked as --model is, and kept
	w = besideWorld(t)
	code, out, errOut = w.run(nil, "ext", "add", "claude-code", "--set", "models.default=anthropic/claude-nope", "--yes")
	if code != 0 || !strings.Contains(w.extensions(), `"claude-code":{"models":{"default":"anthropic/claude-nope"}}`) ||
		!strings.Contains(errOut, "abox: warning: model claude-nope was not found for provider anthropic") {
		t.Errorf("--set models.default: exit %d, extensions %s: %s\n%s", code, w.extensions(), errOut, out)
	}
}
