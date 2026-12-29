package ext

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// Models: manifest checks, service placeholders, risk, ABOX_EXT_MODELS, and selection with its refusals.

const modelOption = `"llm": {"type": "object", "description": "Its model.", "required": ["provider", "model"],
    "properties": {"provider": {"type": "string", "format": "provider-id", "description": "A provider."},
      "model": {"type": "string", "description": "A model."}, "base_url": {"type": "string", "format": "http-url", "description": "An endpoint."},
      "reasoning": {"type": "string", "description": "How much."}}}`

func modelProblems(t *testing.T, options, extra string) string {
	t.Helper()
	if options != "" {
		options = ", " + options
	}
	data := `{"id": "case", "version": "1.0.0", "name": "Case", "description": "A case.",
  "options": {` + modelOption + `, "word": {"type": "string", "default": "hi", "description": "A word."}` + options + `}, ` + extra + `}`
	m, err := Parse([]byte(data), "case")
	if err != nil {
		return err.Error()
	}
	return strings.Join(m.Check("case", func(string) bool { return true }), "\n")
}

func TestTheModelsChecks(t *testing.T) {
	valid := `"models": {"llm": {"option": "llm", "apis": ["openai", "anthropic", "gemini"]},
    "fast": {"option": "llm", "apis": ["anthropic"]}},
  "services": {"ask": {"run": ["/usr/bin/ask", "--model={{models.llm.model}}"], "models": ["llm", "fast"],
    "env": {"API": "{{models.llm.api}}", "URL": "{{models.llm.base_url}}", "REASONING": "{{models.fast.reasoning}}",
      "KEY": "{{models.fast.credential}}"}}}`
	if got := modelProblems(t, "", valid); got != "" {
		t.Fatalf("valid models: %s", got)
	}
	for extra, want := range map[string]string{
		`"models": {"Big": {"option": "llm", "apis": ["openai"]}}`:                                                                                `models: "Big" is not a model's name`,
		`"models": {"llm": {"apis": ["openai"]}}`:                                                                                                 "models.llm.option is empty",
		`"models": {"llm": {"option": "nope", "apis": ["openai"]}}`:                                                                               `models.llm.option "nope" is not one of the extension's options`,
		`"models": {"llm": {"option": "word", "apis": ["openai"]}}`:                                                                               `models.llm.option "word" is not an object option`,
		`"models": {"llm": {"option": "llm", "apis": []}}`:                                                                                        "models.llm.apis is empty",
		`"models": {"llm": {"option": "llm", "apis": ["Azure!"]}}`:                                                                                `models.llm.apis: "Azure!" is not an API's name`,
		`"models": {"llm": {"option": "llm", "apis": ["openai", "openai"]}}`:                                                                      "models.llm.apis: openai is given twice",
		`"services": {"a": {"run": ["/usr/bin/x"], "models": ["nope"]}}`:                                                                          `services.a.models: "nope" is not one of the extension's models`,
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"a": {"run": ["/usr/bin/x"], "models": ["llm"], "as": "agents"}}`: "services.a.models: an agents' service reads no provider key",
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"a": {"run": ["/usr/bin/x"], "models": ["llm", "llm"]}}`:          "services.a.models: llm is given twice",
		// the placeholders: only a listing service's run and env, a known field
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"a": {"run": ["/usr/bin/x", "{{models.llm.model}}"]}}`:                                          "services.a.run[1]: {{models.llm.model}}: only a service's run and env take a model's placeholders",
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"a": {"run": ["/usr/bin/x"], "models": ["llm"], "stop": ["/usr/bin/x", "{{models.llm.api}}"]}}`: "services.a.stop[1]: {{models.llm.api}}: only a service's run and env take",
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"a": {"run": ["/usr/bin/x"], "models": ["llm"], "env": {"K": "{{models.llm.key}}"}}}`:           "services.a.env.K: {{models.llm.key}}: a model's placeholder is {{models.NAME.FIELD}}, FIELD one of api, provider, model, base_url, reasoning, credential",
		`"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "checks": [{"command": ["/usr/bin/x", "{{models.llm.model}}"]}]`:                                             "checks[0].command[1]: {{models.llm.model}}: only a service's run and env take",
	} {
		if got := modelProblems(t, "", extra); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", extra, got, want)
		}
	}
	// the option is a model's: provider (a provider id) and model required, base_url and reasoning, strings, no other key
	for options, want := range map[string]string{
		`"bad": {"type": "object", "description": "x", "properties": {"provider": {"type": "string", "format": "provider-id", "description": "x"}, "model": {"type": "string", "description": "x"}}}`:                                                                                           "options.bad must have provider, required",
		`"bad": {"type": "object", "description": "x", "required": ["provider", "model"], "properties": {"provider": {"type": "string", "description": "x"}, "model": {"type": "string", "description": "x"}}}`:                                                                                 "options.bad.provider must have format provider-id",
		`"bad": {"type": "object", "description": "x", "required": ["provider", "model"], "properties": {"provider": {"type": "string", "format": "provider-id", "description": "x"}, "model": {"type": "string", "description": "x"}, "temperature": {"type": "number", "description": "x"}}}`: "options.bad.temperature is not a model's (provider, model, base_url, reasoning)",
		`"bad": {"type": "object", "description": "x", "required": ["provider", "model"], "properties": {"provider": {"type": "string", "format": "provider-id", "description": "x"}, "model": {"type": "number", "description": "x"}}}`:                                                        "options.bad.model must be a string",
	} {
		if got := modelProblems(t, options, `"models": {"m": {"option": "bad", "apis": ["openai"]}}`); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", options, got, want)
		}
	}
}

func modelManifest(t *testing.T, extra string) *Manifest {
	t.Helper()
	m, err := Parse([]byte(`{"id": "case", "version": "1.0.0", "name": "Case", "description": "A case.", "options": {`+modelOption+`}, `+extra+`}`), "case")
	if err != nil {
		t.Fatal(err)
	}
	if problems := m.Check("case", func(string) bool { return true }); problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	return m
}

func TestAModelIsAProviderKeyOnTheRisk(t *testing.T) {
	m := modelManifest(t, `"models": {"llm": {"option": "llm", "apis": ["openai"]}}, "services": {"ask": {"run": ["/usr/bin/ask"], "models": ["llm"]}}`)
	r := m.Risk(nil)
	want := RiskReason{Level: RiskElevated, Text: "a provider key: model llm runs on one of the box's model providers, whose sealed API key its service ask reads"}
	if r.Level != RiskElevated || !slices.Contains(r.Reasons, want) {
		t.Errorf("%+v", r)
	}
	m = modelManifest(t, `"models": {"llm": {"option": "llm", "apis": ["openai"]}}`)
	if r := m.Risk(nil); r.Level != RiskElevated || !strings.Contains(r.Reasons[0].Text, "none of its services reads (its hooks are told the model, never the key)") {
		t.Errorf("a model no service reads: %+v", r)
	}
}

// offline knows nothing: a custom provider's block resolves without it.
type offline struct{}

func (offline) Ask(box.CatalogQuery) (*box.HarnessCatalog, bool) { return nil, false }

func doc(t *testing.T, text string) *box.Config {
	t.Helper()
	d, err := box.ParseDoc([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return box.ConfigFrom(d)
}

func TestTheModelsAreSelectedOnTheConfiguration(t *testing.T) {
	m := modelManifest(t, `"models": {"llm": {"option": "llm", "apis": ["openai"]}}`)
	cfg := doc(t, `{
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
	    "case": {},
	    "opencode": {
	      "models": {
	        "default": "mine/m1"
	      }
	    }
	  }
	}`)
	none := box.Keys{Has: func(string) bool { return false }}
	uses := m.SelectModels(cfg, ConfiguredOptions(m, cfg), offline{}, none)
	if len(uses) != 1 || !uses[0].Choice.OK || uses[0].Credential != "provider_mine" || uses[0].Option != "extensions.case.llm" {
		t.Fatalf("%+v", uses)
	}
	if got := uses[0].Resolved(); got != (ResolvedModel{API: "openai", Provider: "mine", Model: "m-1", BaseURL: "https://m.test/v1", Reasoning: "none", Credential: "provider_mine"}) {
		t.Errorf("resolved %+v", got)
	}
	sealed := func(name string) bool { return name == "provider_mine" }
	if r := uses[0].Refusal(func(string) bool { return false }); r != "Case runs on provider mine, which has no key. Run sudo abox provider login mine, or give extensions.case.llm another model" {
		t.Errorf("no key: %s", r)
	}
	if r := uses[0].Refusal(sealed); r != "" {
		t.Errorf("sealed: %s", r)
	}
	// the admin's own choice, from the extension's options
	cfg = doc(t, `{
	  "providers": {
	    "mine": {
	      "settings": {
	        "baseURL": "https://m.test/v1"
	      },
	      "env": [
	        "MINE_KEY"
	      ]
	    }
	  },
	  "extensions": {
	    "case": {
	      "llm": {
	        "provider": "mine",
	        "model": "big",
	        "base_url": "https://proxy.test/v1",
	        "reasoning": "high"
	      }
	    }
	  }
	}`)
	uses = m.SelectModels(cfg, ConfiguredOptions(m, cfg), offline{}, none)
	if got := uses[0].Resolved(); got != (ResolvedModel{API: "openai", Provider: "mine", Model: "big", BaseURL: "https://proxy.test/v1", Reasoning: "high", Credential: "provider_mine"}) {
		t.Errorf("an own choice: %+v", got)
	}
	// none: the words name the extension and its option
	cfg = doc(t, `{"extensions": {"case": {}}}`)
	uses = m.SelectModels(cfg, ConfiguredOptions(m, cfg), offline{}, none)
	if r := uses[0].Refusal(sealed); r != "Case has no model it can use: no model is configured for Case (set extensions.case.llm, a small model or a default model)" {
		t.Errorf("no model: %s", r)
	}
	if got := uses[0].Resolved(); got != (ResolvedModel{}) {
		t.Errorf("a model that does not resolve fills nothing: %+v", got)
	}
}

func TestTheHooksAreToldTheModels(t *testing.T) {
	m := modelManifest(t, `"models": {"llm": {"option": "llm", "apis": ["openai", "anthropic"]}}`)
	env := ModelsEnv(m, map[string]ResolvedModel{"llm": {API: "anthropic", Provider: "anthropic", Model: "claude-haiku-5-5", Credential: "provider_anthropic"}})
	var got map[string]map[string]string
	if err := json.Unmarshal([]byte(env), &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"api": "anthropic", "provider": "anthropic", "model": "claude-haiku-5-5", "base_url": "", "reasoning": "", "credential": "provider_anthropic"}; !maps.Equal(got["llm"], want) {
		t.Errorf("ABOX_EXT_MODELS %s", env)
	}
	list := HookEnv{ID: "case", Models: env}.List()
	if !slices.Contains(list, "ABOX_EXT_MODELS="+env) {
		t.Errorf("the hooks' environment: %q", list)
	}
	if env := ModelsEnv(m, nil); env != "{}" {
		t.Errorf("models none of which resolves: %q", env)
	}
	plain := modelManifest(t, `"data": {"dirs": ["/var/lib/case"]}`)
	if env := ModelsEnv(plain, nil); env != "" || slices.ContainsFunc(HookEnv{ID: "case"}.List(), func(s string) bool { return strings.HasPrefix(s, "ABOX_EXT_MODELS=") }) {
		t.Errorf("no models, no variable: %q", env)
	}
}
