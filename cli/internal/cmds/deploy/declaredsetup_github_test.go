package deploy_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// On GitHub's real manifest: an install with no terminal asks nothing and its next steps name GitHub's setup command
// (Manifest.SetupCommand) when the box reports it not connected; a flag that chose (an option of github, a credential
// given) names none; a tree without the github extension names none.
func TestTheInstallsNextStepNamesGitHubSetup(t *testing.T) {
	data, err := os.ReadFile("../../../../extensions/github/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ext.Parse(data, "")
	if err != nil {
		t.Fatal(err)
	}
	setup := "abox " + m.SetupCommand()
	// the box reports GitHub not connected only when the flags did not choose for it (an auth=token box asks no App key)
	install := func(t *testing.T, withGitHub, notConnected bool, flags ...string) string {
		t.Helper()
		w := newWorld(t)
		if withGitHub {
			path := filepath.Join(w.source, "extensions", "github", "extension.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		w.h.Env.Executable = func() (string, error) { return "/usr/local/bin/abox", nil }
		w.boxIs(ubuntu)
		w.staged()
		w.h.Runner.OnCmd(ssh("install.sh"))
		w.cleaned()
		status := `{"credentials":[]}`
		if notConnected {
			status = `{"credentials":[{"name":"github_app_key","owner":"github","sealed":false,"not_connected":"sudo abox github setup"}]}`
		}
		w.h.Runner.OnCmd(ssh("auth status --json")).Prints(status)
		w.h.Runner.OnCmd(ssh("repos list --json")).Prints(`{"repos":["a/b"]}`)
		w.h.Runner.OnCmd(ssh("status --json")).Prints(`{"paused":false}`)
		args := append([]string{"install", "admin@my-box.example", "--source", w.source, "--non-interactive"}, flags...)
		if code := w.run(args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", flags, code, w.h.Err.String())
		}
		for _, c := range w.h.Runner.Recorded() {
			if strings.Contains(last(c.Cmd), "ext op github") {
				t.Errorf("%v: asked the box %s", flags, last(c.Cmd))
			}
		}
		if strings.Contains(w.h.Err.String(), "GitHub App") {
			t.Errorf("%v: err %q", flags, w.h.Err.String())
		}
		return w.h.Out.String()
	}
	// named once
	if out := install(t, true, true); !strings.Contains(out, "next:\n  "+setup+"  ") || strings.Count(out, setup) != 1 {
		t.Errorf("the next steps lack %q, or name it twice:\n%s", setup, out)
	}
	// a flag that chose: none, even from a box that reports the App's key not connected
	for _, flags := range [][]string{{"--option", "github.auth=token"}, {"--credential", "github_token=/etc/t"}} {
		if out := install(t, true, true, flags...); strings.Contains(out, setup) {
			t.Errorf("%v: the next steps name %q:\n%s", flags, setup, out)
		}
	}
	if out := install(t, false, false); strings.Contains(out, setup) {
		t.Errorf("no github extension: %q", out)
	}
}
