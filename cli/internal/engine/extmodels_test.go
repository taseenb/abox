package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An extension's model on the engine's side: an unresolvable model or unsealed provider key refuses the install or
// update; a service listing it loads the key; hooks are told the model; an unchanged extension is not refused and its
// units stay when its model no longer runs.

const mineConfig = `{
  "providers": {
    "mine": {
      "settings": {
        "baseURL": "https://m.test/v1"
      },
      "env": [
        "MINE_KEY"
      ],
      "models": {
        "m1": {
          "modelID": "m-1"
        }
      }
    }
  },
  "extensions": {
    "ext-test": {
      "greeting": "hi",
      "ports": {
        "api": 18080
      }
    },
    "opencode": {
      "models": {
        "default": "mine/m1"
      }
    }
  }
}`

func (w *extWorld) withModel() {
	w.t.Helper()
	writeHarnessStub(w.t, w.catalog)
	w.edit("ext-test", func(m map[string]any) {
		object(m, "options")["llm"] = map[string]any{"type": "object", "description": "Its model.", "required": []any{"provider", "model"},
			"properties": map[string]any{
				"provider": map[string]any{"type": "string", "format": "provider-id", "description": "A provider."},
				"model":    map[string]any{"type": "string", "description": "A model."}}}
		m["models"] = map[string]any{"llm": map[string]any{"option": "llm", "apis": []any{"openai"}}}
		svc := object(object(m, "services"), "ext-test")
		svc["models"] = []any{"llm"}
		svc["env"] = map[string]any{"LLM_API": "{{models.llm.api}}", "LLM_MODEL": "{{models.llm.model}}",
			"LLM_BASE_URL": "{{models.llm.base_url}}", "LLM_REASONING": "{{models.llm.reasoning}}", "LLM_KEY": "{{models.llm.credential}}"}
	})
}

func (w *extWorld) config(text string) *box.Config {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(text))
	if err != nil {
		w.t.Fatal(err)
	}
	return box.ConfigFrom(doc)
}

func TestAModelThatCannotRunRefusesTheInstall(t *testing.T) {
	w := newExtWorld(t)
	w.withModel()
	cfg := w.config(mineConfig)
	noKey := "Test extension runs on provider mine, which has no key. Run sudo abox provider login mine, or give extensions.ext-test.llm another model"
	if lines := w.e.Refusals(cfg); !slices.Equal(lines, []string{"ERROR: extensions.ext-test: " + noKey}) {
		t.Errorf("the check: %q", lines)
	}
	desired, err := w.e.desiredFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Plan(desired); err == nil || err.Error() != "extension ext-test: "+noKey {
		t.Errorf("the plan: %v", err)
	}
	none := w.config(strings.Replace(mineConfig, `"default": "mine/m1"`, "", 1))
	if lines := w.e.Refusals(none); !slices.Equal(lines, []string{"ERROR: extensions.ext-test: Test extension has no model it can use: " +
		"no model is configured for Test extension (set extensions.ext-test.llm, a small model or a default model)"}) {
		t.Errorf("no model: %q", lines)
	}
	if len(w.state()) != 0 {
		t.Errorf("a refused extension was recorded: %v", w.state())
	}
}

func TestAServiceLoadsItsModelsKey(t *testing.T) {
	w := newExtWorld(t)
	w.withModel()
	writeTestFile(t, w.e.B.Store.File("provider_mine"), "sealed", 0o600)
	cfg := w.config(mineConfig)
	if lines := w.e.Refusals(cfg); lines != nil {
		t.Fatalf("a sealed key is refused: %q", lines)
	}
	desired, err := w.e.desiredFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if env := w.e.hookEnv(w.e.Cat["ext-test"], ext.HookBackup, desired["ext-test"]).List(); !slices.Contains(env,
		`ABOX_EXT_MODELS={"llm":{"api":"openai","provider":"mine","model":"m-1","base_url":"https://m.test/v1","reasoning":"none","credential":"provider_mine"}}`) {
		t.Errorf("the hooks' environment %q", env)
	}
	w.mustApply(desired)
	unit := w.read(filepath.Join(w.p.Systemd, "abox-ext-test.service"))
	for _, want := range []string{
		"\nLoadCredentialEncrypted=provider_mine:" + w.p.Credstore + "/" + box.CredentialFile("provider_mine") + "\n",
		" -" + w.root + "/run/credentials/abox-ext-test.service\n",
		"\nEnvironment=\"LLM_API=openai\"\n", "\nEnvironment=\"LLM_MODEL=m-1\"\n", "\nEnvironment=\"LLM_BASE_URL=https://m.test/v1\"\n",
		"\nEnvironment=\"LLM_REASONING=none\"\n", "\nEnvironment=\"LLM_KEY=provider_mine\"\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("the unit has no %q:\n%s", want, unit)
		}
	}

	// installed, and the configuration leaves it: not refused when its key goes, and its units stay as they are
	if err := w.e.B.Store.Remove("provider_mine"); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	w.err.Reset()
	if lines := w.e.Refusals(cfg); lines != nil {
		t.Errorf("an installed extension the configuration leaves: %q", lines)
	}
	w.mustApply(desired)
	if again := w.read(filepath.Join(w.p.Systemd, "abox-ext-test.service")); again != unit {
		t.Errorf("the units changed:\n%s", again)
	}
	if !strings.Contains(w.err.String(), "extension ext-test: Test extension runs on provider mine, which has no key") ||
		!strings.Contains(w.err.String(), "Its units were not changed") {
		t.Errorf("no warning:\n%s", w.text())
	}
	changed := w.config(strings.Replace(mineConfig, `"greeting": "hi"`, `"greeting": "hello"`, 1))
	if lines := w.e.Refusals(changed); len(lines) != 1 || !strings.Contains(lines[0], noKeyOf("mine")) {
		t.Errorf("an update: %q", lines)
	}
}

func noKeyOf(id string) string { return "runs on provider " + id + ", which has no key" }

// A harness's hooks and checks get the names of its sealed provider keys, none on a sign-in; an extension that is not a
// harness gets no such variable.
func TestAHarnessHookGetsItsSealedKeysNames(t *testing.T) {
	w := newExtWorld(t)
	stubs, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join("..", "ext", "testdata", "stubharness"), ext.OriginAbox)
	if problems != nil {
		t.Fatal(problems)
	}
	harness := stubs["stubharness"]
	writeTestFile(t, w.p.ConfigDeployed, mineConfig, 0o644)
	if env := w.e.hookEnv(harness, CheckRole, nil).List(); !slices.Contains(env, "ABOX_SEALED_KEYS=") {
		t.Errorf("a sign-in: %q", env)
	}
	writeTestFile(t, w.e.B.Store.File("provider_mine"), "sealed", 0o600)
	if env := w.e.hookEnv(harness, CheckRole, nil).List(); !slices.Contains(env, "ABOX_SEALED_KEYS=provider_mine") {
		t.Errorf("an API key: %q", env)
	}
	if env := w.e.hookEnv(w.e.Cat["ext-test"], CheckRole, nil).List(); slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "ABOX_SEALED_KEYS=") }) {
		t.Errorf("not a harness: %q", env)
	}
}
