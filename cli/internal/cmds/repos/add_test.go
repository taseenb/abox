package repos_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// repos add OWNER/REPO without values plans and applies through repos.add: on a terminal it shows the plan and asks
// Apply the plan? (a no changes nothing), --yes applies without asking, and with no terminal nothing changes and the
// --yes command is named. No hint names config sync.
func TestAddPlansAsksAndApplies(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	before := mustRead(t, w.src)
	code, out, errOut := w.run("repos", "add", "o/r", "--base", "dev")
	// the repo host is asked and the entry checked first, as each verb's refusals come first
	if code != 1 || out != "✓ The repo host sees o/r · default branch main, public\n" || notRendered.ReplaceAllString(errOut, "") != "abox: Not applied, because there is no terminal to ask. "+
		"Run sudo abox repos add o/r --base dev --yes to apply it.\n" {
		t.Errorf("no terminal: exit %d %q %q", code, out, errOut)
	}
	if code, _, errOut := w.run("repos", "add", "o/r", "--json"); code != 2 ||
		!strings.Contains(errOut, "repos add --json needs --yes, because --json asks no questions") {
		t.Errorf("--json: exit %d %q", code, errOut)
	}
	w.terminal("")
	w.h.Prompt.Answers = []string{"n"}
	code, out, errOut = w.runAs("repos", "add", "o/r")
	if code != 0 || !strings.Contains(out, "differences to deploy") || !strings.HasSuffix(out, "nothing was changed\n") {
		t.Errorf("no: exit %d %q %q", code, out, errOut)
	}
	if got := w.h.Prompt.Questions; len(got) != 1 || got[0] != "Apply the plan? [Y/n] " {
		t.Errorf("asked %q", got)
	}
	if mustRead(t, w.src) != before {
		t.Fatal("a no or no terminal changed the file")
	}
	w.terminal("")
	w.h.Prompt.Answers = []string{"y"}
	code, out, errOut = w.runAs("repos", "add", "o/r")
	if code != 0 || !strings.Contains(out, "differences to deploy") || !strings.Contains(out, "✓ Applied · nothing to restart") ||
		!strings.HasSuffix(out, "added o/r (base main)\n") {
		t.Errorf("yes: exit %d %q %q", code, out, errOut)
	}
	code, out, errOut = w.run("repos", "add", "o/s", "--base", "dev", "--yes")
	if code != 0 || !strings.HasSuffix(out, applied+"added o/s (base dev)\n") {
		t.Errorf("--yes: exit %d %q %q", code, out, errOut)
	}
	if strings.Contains(out+errOut, "config sync") {
		t.Errorf("a hint names config sync: %q %q", out, errOut)
	}
	if got := entry(t, w, 1); !strings.HasPrefix(got, `{"slug":"o/s","base":"dev",`) {
		t.Errorf("the entry: %s", got)
	}
}

// The scripted form on the box (values given) plans through repos.add as the planned form does: the repo host's refusal
// comes before the question; the plan, which applies the admin's whole file, shows an entry pending there (o/s, written
// --edit-only) before Apply the plan?; a no sets no value and changes nothing.
func TestTheScriptedFormOnTheBoxPlansFirst(t *testing.T) {
	w := newWorld(t)
	w.catalog()
	file := filepath.Join(t.TempDir(), "app.env")
	w.write(file, []byte("APP_MODE=staging-box\n"), 0o600)
	if code, _, errOut := w.run("repos", "add", "o/s", "--edit-only"); code != 0 {
		t.Fatalf("--edit-only: exit %d %q", code, errOut)
	}
	before := mustRead(t, w.src)
	values := filepath.Join(w.root, "etc", "abox", "repo-env", "o__r.env")
	w.terminal("")
	w.h.Prompt.Answers = []string{"n"}
	code, out, errOut := w.runAs("repos", "add", "o/r", "--env-file", file, "--plain", "APP_MODE")
	asked := strings.Index(out, "nothing was changed")
	if code != 0 || !strings.Contains(out, "differences to deploy") || !strings.Contains(out, "o/s") || asked < strings.Index(out, "o/s") {
		t.Errorf("no: exit %d %q %q", code, out, errOut)
	}
	if got := w.h.Prompt.Questions; len(got) != 1 || got[0] != "Apply the plan? [Y/n] " {
		t.Errorf("asked %q", got)
	}
	if mustRead(t, w.src) != before {
		t.Error("a no changed the admin's file")
	}
	if _, err := os.Stat(values); err == nil {
		t.Error("a no set a value")
	}
	w.unbind()
	contracttest.BindRepoHost(t, w.root, &contracttest.RepoHostFake{})
	w.terminal("")
	w.h.Prompt.Answers = []string{"y"}
	if code, out, errOut := w.runAs("repos", "add", "o/missing", "--env-file", file, "--plain", "APP_MODE"); code == 0 ||
		!strings.Contains(errOut, "o/missing") || len(w.h.Prompt.Questions) != 0 || strings.Contains(out, "differences to deploy") {
		t.Errorf("refused: exit %d %q %q asked %q", code, out, errOut, w.h.Prompt.Questions)
	}
	w.unbind()
	w.bind()
	w.terminal("")
	w.h.Prompt.Answers = []string{"y"}
	code, out, errOut = w.runAs("repos", "add", "o/r", "--env-file", file, "--plain", "APP_MODE")
	if code != 0 || !strings.Contains(out, "✓ Set 1 value") || !strings.HasSuffix(out, "added o/r with 1 value and applied the configuration\n") {
		t.Errorf("yes: exit %d %q %q", code, out, errOut)
	}
	if strings.Contains(errOut, "not one of this box's repositories yet") {
		t.Errorf("the values' pending warning, on the way to the apply that adds it: %q", errOut)
	}
	if _, err := os.Stat(values); err != nil {
		t.Errorf("the value: %v", err)
	}
}
