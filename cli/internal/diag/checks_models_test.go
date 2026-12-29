package diag

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// notesRecord: an installed extension's record that keeps its manifest, with a model (models.llm).
const notesRecord = `,"extensions":{"notes":{"v":3,"origin":"outside","version":"1.0.0","status":"installed","manifest":` +
	`{"id":"notes","version":"1.0.0","name":"Notes","description":"A case.",` +
	`"options":{"llm":{"type":"object","description":"Its model.","required":["provider","model"],"properties":{` +
	`"provider":{"type":"string","format":"provider-id","description":"A provider."},"model":{"type":"string","description":"A model."}}}},` +
	`"models":{"llm":{"option":"llm","apis":["openai"]}}}}}`

func (w *doctorWorld) extensionLines(id string) []Check {
	w.t.Helper()
	w.d.forget()
	w.d.report = Checkup{}
	var out []Check
	for _, c := range w.checkup((*Doctor).checkProviderCredentials).Checks {
		if c.Name == "extension "+id {
			out = append(out, c)
		}
	}
	return out
}

// The doctor names an installed extension's model with no key or that does not resolve.
func TestAnInstalledExtensionsModelIsChecked(t *testing.T) {
	w := newDoctorWorld(t)
	w.writeManifest(notesRecord)
	w.write("etc/abox/config.json", `{"providers":{"anthropic":{"settings":{"baseURL":"https://api.anthropic.test"}}},`+
		`"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash","small":"anthropic/claude-haiku-5-5"}}}}`, 0o644)
	wantChecks(t, w.extensionLines("notes"), warn("extension notes", "Notes runs on anthropic/claude-haiku-5-5 (small model) but provider "+
		"anthropic has no key, so its units keep the model they had and an update is refused. Run sudo abox provider login anthropic, "+
		"or set extensions.notes.llm to give Notes another model"))
	// the provider an installed extension's model runs on is one the doctor checks the key of
	var named bool
	for _, c := range w.d.report.Checks {
		named = named || c.Name == "provider anthropic"
	}
	if !named {
		t.Errorf("the model's provider is not checked: %s", showChecks(w.d.report.Checks))
	}
	w.write("etc/credstore.encrypted/abox-provider-anthropic.cred", "sealed", 0o600)
	if lines := w.extensionLines("notes"); len(lines) != 0 {
		t.Errorf("a sealed key: %s", showChecks(lines))
	}

	w.write("etc/abox/config.json", `{}`, 0o644)
	wantChecks(t, w.extensionLines("notes"), warn("extension notes", "Notes's model llm no longer resolves, so its units keep the one "+
		"they had and an update is refused: no model is configured for Notes (set extensions.notes.llm, a small model or a default model)"))

	w.writeManifest()
	if lines := w.extensionLines("notes"); len(lines) != 0 {
		t.Errorf("not installed: %s", showChecks(lines))
	}
}

// In the Claude sign-in mode the harness's own Anthropic models need no key; an extension's still warns.
func TestTheClaudeSignInNeedsNoKey(t *testing.T) {
	w := newDoctorWorld(t)
	cfg := `{"extensions":{"claude-code":{"models":{"default":"anthropic/claude-sonnet-5-5"}}%s}}`
	providerLine := func() []Check {
		w.d.forget()
		w.d.report = Checkup{}
		var out []Check
		for _, c := range w.checkup((*Doctor).checkProviderCredentials).Checks {
			if c.Name == "provider anthropic" {
				out = append(out, c)
			}
		}
		return out
	}
	w.write("etc/abox/config.json", fmt.Sprintf(cfg, ""), 0o644)
	wantChecks(t, providerLine(), Check{StatusOK, "provider anthropic", "no key. The harness's runs use its own sign-in. Run sudo abox claude status to see it", ""})
	// as root, the sign-in's end from the file Claude's manifest declares
	w.d.root = true
	creds, err := filepath.Rel(w.root, filepath.Join(w.d.ab.Agents().Home, ".claude", ".credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if w.d.ab.Agents().Home == w.p.Home {
		t.Fatalf("the agents' home is the service account's: %s", w.p.Home)
	}
	wantChecks(t, providerLine(), warn("provider anthropic", "no key, and the harness is not signed in. Run sudo abox harness login claude-code"))
	// the service account's home is not where the harness keeps its sign-in
	served, err := filepath.Rel(w.root, filepath.Join(w.p.Home, ".claude", ".credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.write(served, `{"claudeAiOauth":{"refreshTokenExpiresAt":4102444800000}}`, 0o600)
	wantChecks(t, providerLine(), warn("provider anthropic", "no key, and the harness is not signed in. Run sudo abox harness login claude-code"))
	w.write(creds, `{"claudeAiOauth":{"accessToken":"sk-ant-oat-x","expiresAt":1,"refreshTokenExpiresAt":946684800000}}`, 0o600)
	wantChecks(t, providerLine(), warn("provider anthropic", "no key, and the harness's sign-in ended on 2000-01-01. Run sudo abox harness login claude-code"))
	for _, text := range []string{
		`{"claudeAiOauth":{"refreshTokenExpiresAt":4102444800000}}`, // 2100-01-01: still signed in
		`{"claudeAiOauth":{"refreshTokenExpiresAt":"soon"}}`,        // no number: the configuration's words
		`{"claudeAiOauth":{}}`,
		`not json`,
	} {
		w.write(creds, text, 0o600)
		wantChecks(t, providerLine(), Check{StatusOK, "provider anthropic", "no key. The harness's runs use its own sign-in. Run sudo abox claude status to see it", ""})
	}
	// a link is never followed, even to a file that says the sign-in ended
	w.write("elsewhere.json", `{"claudeAiOauth":{"refreshTokenExpiresAt":946684800000}}`, 0o600)
	if err := os.Remove(filepath.Join(w.root, creds)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.root, "elsewhere.json"), filepath.Join(w.root, creds)); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, providerLine(), Check{StatusOK, "provider anthropic", "no key. The harness's runs use its own sign-in. Run sudo abox claude status to see it", ""})
	w.d.root = false
	w.writeManifest(notesRecord)
	w.write("etc/abox/config.json", fmt.Sprintf(cfg, `,"notes":{"llm":{"provider":"anthropic","model":"claude-haiku-5-5"}}`), 0o644)
	wantChecks(t, providerLine(), warn("provider anthropic", "no key sealed. Run sudo abox provider login anthropic"))
}

// Each configured model is one the active harness's catalog can run; an unanswered catalog is the server check's.
func TestEachRolesModelIsTheHarnesss(t *testing.T) {
	w := newDoctorWorld(t)
	answer, err := box.ParseHarnessCatalog([]byte(`{"providers":[{"id":"deepseek","name":"DeepSeek","key":{"env":["DEEPSEEK_API_KEY"],"sealed":false},"custom":false}],` +
		`"models":[{"provider":"deepseek","id":"deepseek-flash","name":"Flash","variants":["low","high"]}],"next":null}`))
	if err != nil {
		t.Fatal(err)
	}
	w.d.cat = fakeCatalog{answer: answer, ok: true}
	w.write("etc/abox/config.json", `{"extensions":{"opencode":{"models":{"default":"deepseek/deepseek-flash#high",`+
		`"small":"deepseek/nope","roles":{"lead":"deepseek/deepseek-flash#ultra"}}}}}`, 0o644)
	var got []Check
	for _, c := range w.checkup((*Doctor).checkProviderCredentials).Checks {
		if strings.HasPrefix(c.Name, "model ") && c.Name != "model price" {
			got = append(got, c)
		}
	}
	label := w.d.harnessLabel()
	if len(got) != 2 || got[0] != fail("model small", "deepseek/nope cannot run on "+label+": model nope was not found for provider deepseek "+
		"(some of its models: deepseek-flash). Choose another with sudo abox model") ||
		got[1].Name != "model role lead" || got[1].Status != StatusFail ||
		!strings.HasPrefix(got[1].Detail, "deepseek/deepseek-flash#ultra cannot run on "+label+": ") || !strings.Contains(got[1].Detail, "ultra") {
		t.Errorf("%s", showChecks(got))
	}
	w.d.cat = fakeCatalog{}
	w.d.forget()
	w.d.report = Checkup{}
	got = nil
	for _, c := range w.checkup((*Doctor).checkProviderCredentials).Checks {
		if strings.HasPrefix(c.Name, "model ") && c.Name != "model price" {
			got = append(got, c)
		}
	}
	if len(got) != 0 {
		t.Errorf("no catalog: %s", showChecks(got))
	}
}
