package deploy_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The client's install offers it only once the box is connected: not connected, it names the setup's command.
func TestTheClientOffersTheWizardOnlyOnceTheHostIsConnected(t *testing.T) {
	data, err := os.ReadFile("../../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, connected := range []bool{false, true} {
		w := newWorld(t)
		path := filepath.Join(w.source, "extensions", "github", "extension.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh("install.sh"))
		w.cleaned()
		not := `,"not_connected":"sudo abox github setup"`
		if connected {
			not = ""
		}
		w.h.Runner.OnCmd(ssh("auth status --json")).Prints(`{"credentials":[{"name":"github_app_key","owner":"github"` + not + `}]}`)
		w.h.Runner.OnCmd(ssh("repos list --json")).Prints(`{"repos":[]}`)
		w.h.Runner.OnCmd(ssh("status --json")).Prints(`{"paused":true}`)
		w.h.Env.Executable = func() (string, error) { return "/usr/local/bin/abox", nil }
		w.h.Prompt.Answers = []string{"n"}
		if code := w.run("install", "admin@my-box.example", "--source", w.source); code != 0 {
			t.Fatalf("exit %d: %s", code, w.h.Err.String())
		}
		out := w.h.Out.String()
		asked := strings.Contains(strings.Join(w.h.Prompt.Questions, "|"), "Add a repository?")
		said := strings.Contains(out, "The box is not connected to GitHub yet. Run abox github setup, then add a repository with abox repos add\n")
		if asked != connected || said == connected {
			t.Errorf("connected %v: asked %q, out %q", connected, w.h.Prompt.Questions, out)
		}
	}
}
