package apply

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// homeTarget is the plan's check too (EnsureNamespaceDirs is only a second line): a home file is a declared target, in
// its extension's ~/.ID/ (not a prefix sibling), in its clean form.
func TestHomeTargetIsADeclaredPathInItsExtensionsNamespace(t *testing.T) {
	home := "/home/agents"
	targets := map[string]string{".memx/agent.json": "memx", ".memxevil/x.json": "memx", ".other/x.json": "memx",
		".memx/../x": "memx", ".memx//a": "memx", ".memx/./a": "memx", ".memx": "memx"}
	for rel, want := range map[string]string{
		".memx/agent.json": "",
		".memx/undeclared": "not a plugin configuration that an extension declares",
		".memxevil/x.json": "outside the memx extension's ~/.memx/",
		".other/x.json":    "outside the memx extension's ~/.memx/",
		".memx/../x":       "not a plugin configuration that an extension declares",
		".memx//a":         "not a plugin configuration that an extension declares",
		".memx/./a":        "not a plugin configuration that an extension declares",
		".memx":            "outside the memx extension's ~/.memx/",
	} {
		got, err := homeTarget(home, rel, targets)
		switch {
		case want == "" && (err != nil || got != home+"/"+rel):
			t.Errorf("%s: %q, %v", rel, got, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %q, %v; want %q", rel, got, err, want)
		}
	}
}

// The read-only plan refuses a home file outside its extension's folder too, before anything is written.
func TestThePlanRefusesAHomeFileOutsideItsExtensionsFolder(t *testing.T) {
	answer := `{"files":{}}`
	w, _ := stubWorld(t, &answer)
	if err := os.MkdirAll(w.b.Agents().Home, 0o755); err != nil {
		t.Fatal(err)
	}
	targets := map[string]string{".other/x.json": "memx", ".memxevil/x.json": "memx"}
	for rel := range targets {
		if _, err := w.b.PlanHarnessFiles(t.TempDir(), HarnessRender{Home: map[string]string{rel: "x"}}, targets); err == nil {
			t.Errorf("the plan accepted %s", rel)
		}
	}
}

// The render's restart paths are each a clean path inside its folder.
func TestTheRenderRestartPathsAreCleanAndInsideTheFolder(t *testing.T) {
	for _, bad := range []string{"../x", "a/../b", `a\b`, "", "/abs", "./a", "a//b"} {
		restart, _ := json.Marshal([]string{bad})
		if _, err := ParseHarnessRender([]byte(`{"files":{},"restart":` + string(restart) + `}`)); err == nil || !strings.Contains(err.Error(), "restart") {
			t.Errorf("restart %q: %v", bad, err)
		}
	}
	if _, err := ParseHarnessRender([]byte(`{"files":{},"restart":["a/b","x"]}`)); err != nil {
		t.Error(err)
	}
}
