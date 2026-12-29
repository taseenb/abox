package creds

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// The abox slot (models.abox) is set and cleared as the small model is; clearing it gives `abox ask` the default model.
func TestModelSetWritesAndClearsTheAboxSlot(t *testing.T) {
	w := modelBox(t)
	admin := filepath.Join(w.root, "home", "tester", ".abox", "config.json")
	key := w.write("k.env", "provider_deepseek="+fixtureKey+"\n")
	code, out, errOut := w.run("model", "set", "abox", "deepseek/deepseek-flash", "--no-test", "--secret-file", key)
	if want := "✓ abox → deepseek/deepseek-flash  $0.15 in / $0.6 out per 1M\n✓ deepseek's key sealed, not tested\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("set: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	if data, _ := os.ReadFile(admin); !strings.Contains(string(data), `"abox": "deepseek/deepseek-flash"`) {
		t.Errorf("the admin's configuration: %s", data)
	}
	code, out, errOut = w.run("model", "set", "abox", "--clear")
	if code != 0 || out != "✓ abox cleared · abox ask uses the default model\n✗ The configuration was not applied\n" ||
		!strings.Contains(errOut, "extensions.opencode.models.abox = (cleared)\n") {
		t.Errorf("clear: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
	if data, _ := os.ReadFile(admin); strings.Contains(string(data), `"abox"`) {
		t.Errorf("cleared, the admin's configuration: %s", data)
	}
	w.swept(out, errOut)
	if code, _, errOut := w.run("model", "set", "abox", "small", "a/b"); code != 2 || !strings.Contains(errOut, "model set takes one of default, small or abox") {
		t.Errorf("two slots: %d %q", code, errOut)
	}
	// the default is the one slot that cannot be cleared: the refusal names those that can
	if code, _, errOut := w.run("model", "set", "default", "--clear"); code != 1 ||
		!strings.Contains(errOut, "abox: only the small model, the abox model and a role's model can be cleared. Run ") {
		t.Errorf("the default cleared: %d %q", code, errOut)
	}
}

// model show lists the abox slot after small; a provider's key stays while the abox slot runs on it.
func TestTheAboxSlotIsShownAndHoldsItsKey(t *testing.T) {
	w := newBox(t)
	path := filepath.Join(w.root, "etc", "abox", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"schema_version": 4, "providers": {"mine": {"env": ["MINE_KEY"], "settings": {"baseURL": "https://mine.test/v1"}}},
	  "extensions": {"opencode": {"models": {"default": "deep/flash", "small": "deep/mini", "abox": "mine/m1"}}}}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(w.cred(box.CredentialFile("provider_mine"))), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.cred(box.CredentialFile("provider_mine")), []byte("sealed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := w.run("model", "show")
	lines := strings.Split(out, "\n")
	if code != 0 || len(lines) < 4 || !strings.HasPrefix(lines[2], "small ") || !strings.HasPrefix(lines[3], "abox ") ||
		!strings.Contains(lines[3], "mine/m1") {
		t.Errorf("model show: %d\n%s%s", code, out, errOut)
	}
	code, _, errOut = w.run("provider", "logout", "mine")
	if code != 1 || !strings.Contains(errOut, "provider mine is still used by abox model.") {
		t.Errorf("provider logout: %d %q", code, errOut)
	}
	if _, err := os.Stat(w.cred(box.CredentialFile("provider_mine"))); err != nil {
		t.Errorf("the key was removed: %v", err)
	}
}
