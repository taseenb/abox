package creds

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// github installs a github extension (its manifest's credentials and word as the first-party one's: each set by its op,
// which its word's verb runs, used in one auth mode), with config.json's auth set to mode ("" for the default, app).
func (w *world2) github(mode string) func(path, text string) {
	write := w.hello()
	write(filepath.Join(w.root, "etc", "abox", "instance.json"), `{"schema": "abox/instance@1", "schema_version": 1,
  "extensions": {"github": {"v": 3, "origin": "outside", "version": "1.0.0", "status": "failed",
    "manifest": {"id": "github", "version": "1.0.0", "name": "GitHub", "description": "d",
      "options": {"auth": {"type": "string", "enum": ["app", "token"], "default": "app", "description": "d"}},
      "ops": {"set_app": {"summary": "s"}, "set_token": {"summary": "s"}},
      "commands": {"word": "github", "summary": "s", "verbs": {"app": {"summary": "s", "op": "set_app"}, "token": {"summary": "s", "op": "set_token"}}},
      "credentials": {
        "github_token": {"supplied": true, "set_by": "set_token", "when": {"auth": "token"}},
        "github_app_key": {"supplied": true, "set_by": "set_app", "when": {"auth": "app"}},
        "github_webhook": {"supplied": true}}}}}}`)
	config := `{"schema_version": 4}`
	if mode != "" {
		config = `{"schema_version": 4, "extensions": {"github": {"auth": "` + mode + `"}}}`
	}
	write(filepath.Join(w.root, "etc", "abox", "config.json"), config)
	return write
}

func TestAuthSetRefusesACredentialItsExtensionsOpSets(t *testing.T) {
	w := newBox(t)
	write := w.github("")
	secrets := filepath.Join(w.root, "s.env")
	write(secrets, "github_app_key=app_id=1\ngithub_token=t0ken\ngithub_webhook=w\n")
	for name, want := range map[string]string{
		"github_app_key": "abox: github_app_key is tested before it is sealed. Run sudo abox github app\n",
		"github_token":   "abox: github_token is tested before it is sealed. Run sudo abox github token\n",
	} {
		code, out, errOut := w.run("auth", "set", name, "--secret-file", secrets)
		if code != 1 || !strings.HasSuffix(errOut, want) || strings.Contains(out+errOut, "sealed (") {
			t.Errorf("%s: %d %q %q", name, code, out, errOut)
		}
		if _, err := os.Stat(w.cred("abox-" + strings.ReplaceAll(name, "_", "-") + ".cred")); err == nil {
			t.Errorf("%s was sealed", name)
		}
	}
	for _, r := range w.h.Runner.Recorded() {
		if strings.HasPrefix(r.Cmd.Describe(), "systemd-creds encrypt") {
			t.Errorf("a refused credential reached systemd-creds: %s", r.Cmd.Describe())
		}
	}
	// a credential with no set_by is sealed all the same
	if code, out, errOut := w.run("auth", "set", "github_webhook", "--secret-file", secrets); code != 0 ||
		!strings.Contains(out, "github_webhook sealed (extension github's)") {
		t.Errorf("github_webhook: %d %q %q", code, out, errOut)
	}
}

func TestAuthShowsTheOtherModesCredentialAsNotUsed(t *testing.T) {
	for _, c := range []struct{ mode, used, unused, why string }{
		{"", "github_app_key", "github_token", "auth app"},
		{"token", "github_token", "github_app_key", "auth token"},
	} {
		w := newBox(t)
		w.github(c.mode)
		_, out, errOut := w.run("auth", "status")
		var notUsed, missing, webhook string
		for _, line := range strings.Split(out, "\n") {
			switch {
			case strings.Contains(line, c.unused):
				notUsed = line
			case strings.Contains(line, c.used):
				missing = line
			case strings.Contains(line, "github_webhook"):
				webhook = line
			}
		}
		if !strings.HasSuffix(notUsed, " not used ("+c.why+")") || !strings.HasSuffix(missing, " MISSING") ||
			!strings.HasSuffix(webhook, " MISSING") {
			t.Errorf("mode %q:\n%s%s", c.mode, out, errOut)
		}
		_, out, _ = w.run("auth", "status", "--json")
		var v struct {
			Credentials []struct {
				Name    string `json:"name"`
				NotUsed string `json:"not_used"`
				Seal    string `json:"seal"`
			} `json:"credentials"`
		}
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("auth status --json: %v\n%s", err, out)
		}
		for _, cred := range v.Credentials {
			if want := map[bool]string{true: c.why}[cred.Name == c.unused]; cred.NotUsed != want {
				t.Errorf("mode %q: %s's not_used %q, want %q", c.mode, cred.Name, cred.NotUsed, want)
			}
			seal := map[string]string{"github_app_key": "sudo abox github app", "github_token": "sudo abox github token",
				"github_webhook": "sudo abox auth set github_webhook"}[cred.Name]
			if cred.Seal != seal {
				t.Errorf("%s's seal %q, want %q", cred.Name, cred.Seal, seal)
			}
		}
	}
}
