package box

import (
	"strings"
	"testing"
)

// An extension's model (models.NAME): the admin's own choice, else OpenCode's models in turn, on the APIs it speaks.

// memorySpec is Memory's selection, its own choice given as the extension's option is (extensions.hindsight.llm).
func memorySpec(cfg *Config) ModelSpec {
	spec := ModelSpec{Who: "Memory", Option: "extensions.hindsight.llm"}
	if llm, ok := field(cfg.Extension("hindsight"), "llm").(*Object); ok {
		text := func(key string) string { return str(field(llm, key)) }
		spec.Explicit = &ModelOption{Provider: text("provider"), Model: text("model"), BaseURL: text("base_url"), Reasoning: text("reasoning")}
	}
	return spec
}

func TestSelectModel(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	sel := func(text string) string {
		cfg := confOf(t, text)
		return string(SelectModel(cfg, cat, memorySpec(cfg)).JSON())
	}
	cases := map[string]string{
		`{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`:                                     `{"ok":true,"class":"openai","model_id":"deepseek-flash","base_url":"https://api.deepseek.com","source":"default model","provider":"deepseek","ref":"deepseek/deepseek-flash","reasoning":"none"}`,
		`{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "small": "groq/openai/gpt-oss-20b"}}}}`: `{"ok":true,"class":"openai","model_id":"openai/gpt-oss-20b","base_url":"https://api.groq.com/openai/v1","source":"small model","provider":"groq","ref":"groq/openai/gpt-oss-20b","reasoning":"none"}`,
		`{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "small": "azure/x"}}}}`:                 `{"ok":true,"class":"openai","model_id":"deepseek-flash","base_url":"https://api.deepseek.com","source":"default model","provider":"deepseek","ref":"deepseek/deepseek-flash","reasoning":"none"}`,
		`{"extensions": {"opencode": {"models": {"default": "anthropic/claude-haiku-5-5"}}}}`:                                  `{"ok":true,"class":"anthropic","model_id":"claude-haiku-5-5","base_url":"","source":"default model","provider":"anthropic","ref":"anthropic/claude-haiku-5-5","reasoning":""}`,
		`{"extensions": {"opencode": {"models": {"default": "google/gemma-4-31b-it"}}}}`:                                       `{"ok":true,"class":"gemini","model_id":"gemma-4-31b-it","base_url":"","source":"default model","provider":"google","ref":"google/gemma-4-31b-it","reasoning":""}`,
		`{"extensions": {"opencode": {"models": {"default": "zai/glm-5.3-flash", "small": "zai/glm-4.7-flashx"}}}}`:            `{"ok":true,"class":"openai","model_id":"glm-4.7-flashx","base_url":"https://api.z.ai/api/paas/v4","source":"small model","provider":"zai","ref":"zai/glm-4.7-flashx","reasoning":"none"}`,
		// the admin's own choice, its base_url overriding the catalog's
		`{"extensions": {"hindsight": {"llm": {"provider": "groq", "model": "m-1", "reasoning": "low", "base_url": "https://proxy.test/v1"}}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`: `{"ok":true,"class":"openai","model_id":"m-1","base_url":"https://proxy.test/v1","source":"extensions.hindsight.llm","provider":"groq","ref":"groq/m-1","reasoning":"low"}`,
		// a custom provider's block: openai, its models.<m>.modelID
		`{"providers": {"mine": {"settings": {"baseURL": "https://m.test/v1"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1"}}}}, "extensions": {"opencode": {"models": {"default": "mine/m1"}}}}`: `{"ok":true,"class":"openai","model_id":"m-1","base_url":"https://m.test/v1","source":"default model","provider":"mine","ref":"mine/m1","reasoning":"none"}`,
		`{}`: `{"ok":false,"reason":"no model is configured for Memory (set extensions.hindsight.llm, a small model or a default model)"}`,
		// a variant is OpenCode's, not the model's: the extension gets the base
		`{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash#max"}}}}`:                                                                                                                   `{"ok":true,"class":"openai","model_id":"deepseek-flash","base_url":"https://api.deepseek.com","source":"default model","provider":"deepseek","ref":"deepseek/deepseek-flash","reasoning":"none"}`,
		`{"providers": {"mine": {"settings": {"baseURL": "https://m.test/v1"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1"}}}}, "extensions": {"opencode": {"models": {"default": "mine/m1#max"}}}}`: `{"ok":true,"class":"openai","model_id":"m-1","base_url":"https://m.test/v1","source":"default model","provider":"mine","ref":"mine/m1","reasoning":"none"}`,
		`{"extensions": {"opencode": {"models": {"default": "azure/x", "small": "azure/y"}}}}`:                                                                                                                   `{"ok":false,"reason":"the small model: Memory cannot use provider azure (its API is not one Memory supports); the default model: Memory cannot use provider azure (its API is not one Memory supports); set extensions.hindsight.llm to give Memory a model of its own"}`,
		`{"extensions": {"hindsight": {"llm": {"provider": "azure", "model": "m"}}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`:                                                            `{"ok":false,"reason":"Memory cannot use provider azure (its API is not one Memory supports)"}`,
	}
	for cfg, want := range cases {
		if got := sel(cfg); got != want+"\n" {
			t.Errorf("%s\n got %s want %s", cfg, got, want)
		}
	}
	cfg := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`)
	if got := string(SelectModel(cfg, &fixtureCatalog{t: t, missing: true}, memorySpec(cfg)).JSON()); !strings.Contains(got, "catalog is not available") {
		t.Errorf("no catalog: %s", got)
	}
	// an own choice names its provider without a catalog, even when it does not resolve (the key it would need)
	cfg = confOf(t, `{"extensions": {"hindsight": {"llm": {"provider": "google", "model": "m"}}, "opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`)
	if c := SelectModel(cfg, &fixtureCatalog{t: t, missing: true}, memorySpec(cfg)); c.OK || c.Provider != "google" {
		t.Errorf("an own choice's provider: %+v", c)
	}
}

func TestSelectModelFollowsTheExtensionsAPIs(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	both := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "small": "anthropic/claude-haiku-5-5"}}}}`)
	spec := ModelSpec{Who: "Notes", Option: "extensions.notes.model", APIs: []string{"anthropic"}}
	if c := SelectModel(both, cat, spec); !c.OK || c.Class != "anthropic" || c.Source != "small model" {
		t.Errorf("anthropic only: %s", c.JSON())
	}
	spec.APIs = []string{APIOpenAI}
	if c := SelectModel(both, cat, spec); !c.OK || c.Provider != "deepseek" || c.Source != "default model" {
		t.Errorf("openai: the default model: %s", c.JSON())
	}
	// a custom provider's block speaks openai only
	custom := confOf(t, `{"providers": {"mine": {"settings": {"baseURL": "https://m.test/v1"}, "env": ["MINE_KEY"]}}, "extensions": {"opencode": {"models": {"default": "mine/m1"}}}}`)
	if c := SelectModel(custom, cat, ModelSpec{Who: "Notes", Option: "extensions.notes.model", APIs: []string{"gemini"}}); c.OK || !strings.Contains(c.Reason, "Notes cannot use provider mine") {
		t.Errorf("a block without openai: %s", c.JSON())
	}
	if c := SelectModel(confOf(t, `{}`), cat, ModelSpec{Who: "Notes", Option: "extensions.notes.model"}); c.Reason != "no model is configured for Notes (set extensions.notes.model, a small model or a default model)" {
		t.Errorf("no model: %s", c.JSON())
	}
}

func TestModelCredentialIsTheProvidersKey(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	none := Keys{Has: func(string) bool { return false }}
	cfg := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}`)
	c := SelectModel(cfg, cat, memorySpec(cfg))
	if got := c.Credential(none); got != "provider_deepseek" {
		t.Errorf("credential %s", got)
	}
	if got := modelFail("no").Credential(none); got != "" {
		t.Errorf("no provider: %s", got)
	}
}

// The cost notice names the extension; Memory's is the words tests/docs.test.sh holds to the runner's.
func TestModelCostNoticeNamesTheExtension(t *testing.T) {
	if ModelCostNotice("Memory") != "Memory costs are not included in the totals." || ModelCostNotice("Notes") != "Notes costs are not included in the totals." {
		t.Errorf("%q %q", ModelCostNotice("Memory"), ModelCostNotice("Notes"))
	}
}
