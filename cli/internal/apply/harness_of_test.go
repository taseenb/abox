package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// A configuration's harness is a release harness or none (an outside agent-harness@1 provider is not one); the plan
// refuses a config folder that is a file; a home file with the wrong mode is a change.
func TestHarnessOfIsATrustedHarnessOrNone(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`) // no harness installed: the release's catalog is asked
	provides := map[string]ext.Provide{ext.HarnessContract: {Service: "harness"}}
	cat := ext.Catalog{
		"out":   {ID: "out", Origin: ext.OriginOutside, Provides: provides},
		"plain": {ID: "plain", Origin: ext.OriginAbox},
		"own":   {ID: "own", Origin: ext.OriginAbox, Provides: provides},
	}
	for id, want := range map[string]bool{"out": false, "plain": false, "own": true, "missing": false} {
		got := w.b.harnessOf(&box.Config{Harness: id}, cat)
		if (got != nil) != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

func TestThePlanRefusesAConfigFolderThatIsAFileAndFixesAHomeFilesMode(t *testing.T) {
	answer := `{"files":{}}`
	w, _ := stubWorld(t, &answer)
	file := filepath.Join(t.TempDir(), "etc-x")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.PlanHarnessFiles(file, HarnessRender{}, nil); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("a file as the folder: %v", err)
	}
	home := w.b.Agents().Home
	if err := os.MkdirAll(filepath.Join(home, ".memx"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".memx", "agent.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	targets := map[string]string{".memx/agent.json": "memx"}
	f, err := w.b.PlanHarnessFiles(t.TempDir(), HarnessRender{Home: map[string]string{".memx/agent.json": "{}\n"}}, targets)
	if err != nil || len(f.Changed) != 1 || !f.Differs() {
		t.Errorf("the same bytes at 0644 are a change (0600 is the mode): %v %+v", err, f)
	}
}
