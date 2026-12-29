package box

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureCatalog answers as the opencode catalog export does (tests/fixtures/opencode/catalog*.json).
type fixtureCatalog struct {
	t          *testing.T
	missing    bool // no harness catalog
	failOnline bool // the catalog host cannot be reached
	asked      []string
}

func (f *fixtureCatalog) Ask(q CatalogQuery) (*HarnessCatalog, bool) {
	f.t.Helper()
	f.asked = append(f.asked, fmt.Sprintf("catalog provider=%s online=%v", q.Provider, q.Online))
	if f.missing || (q.Online && f.failOnline) {
		return nil, false
	}
	name := "catalog.json"
	if q.Online {
		name = "catalog-online.json"
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "fixtures", "opencode", name))
	if err != nil {
		f.t.Fatal(err)
	}
	c, err := ParseHarnessCatalog(data)
	if err != nil {
		f.t.Fatal(err)
	}
	return filterCatalog(c, q), true
}

// filterCatalog: the contract's answerCatalog for a provider and a query (no paging).
func filterCatalog(c *HarnessCatalog, q CatalogQuery) *HarnessCatalog {
	out := &HarnessCatalog{Providers: []HarnessProvider{}, Models: []HarnessModel{}}
	for _, p := range c.Providers {
		if q.Provider == "" || p.ID == q.Provider {
			out.Providers = append(out.Providers, p)
		}
	}
	for _, m := range c.Models {
		if (q.Provider == "" || m.Provider == q.Provider) && (q.Query == "" || strings.Contains(strings.ToLower(m.Provider+"/"+m.ID+" "+m.Name), strings.ToLower(q.Query))) {
			out.Models = append(out.Models, m)
		}
	}
	return out
}

func cfgOf(t *testing.T, text string) any {
	t.Helper()
	doc, err := ParseDoc([]byte(text))
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return doc
}

// confOf: the Config of text.
func confOf(t *testing.T, text string) *Config {
	t.Helper()
	return ConfigFrom(cfgOf(t, text))
}

func TestProviderIDsAndCredentialNames(t *testing.T) {
	for _, id := range []string{"deepseek", "moonshotai-cn", "a1", "x.y"} {
		if !ValidProviderID(id) {
			t.Errorf("%q should be valid", id)
		}
	}
	for _, id := range []string{"", "Deep", "a_b", "-x", ".x", "a b", "a/b"} {
		if ValidProviderID(id) {
			t.Errorf("%q should be invalid", id)
		}
	}
	if !ValidProviderCredential("provider_deepseek") {
		t.Error("valid credential names refused")
	}
	for _, c := range []string{"gh_token", "provider_", "provider_A", "llm_api_key", "../x"} {
		if ValidProviderCredential(c) {
			t.Errorf("%q should not be a provider credential", c)
		}
	}
	if CredentialFile("provider_deepseek") != "abox-provider-deepseek.cred" {
		t.Error("provider credential file name")
	}
}

func TestReferencedProviders(t *testing.T) {
	cfg := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/m", "small": "groq/openai/gpt-oss-20b", "roles": {"triage": "deepseek/x", "builder": "moonshotai/k", "reviewer": "groq/y"}}}}}`)
	if got := strings.Join(cfg.Referenced(), ","); got != "deepseek,groq,moonshotai" {
		t.Errorf("referenced: %s", got)
	}
	for _, c := range []string{`{}`, `{"extensions": {"opencode": {"models": {"default": "", "small": ""}}}}`} {
		if len(confOf(t, c).Referenced()) != 0 {
			t.Errorf("%s references nothing", c)
		}
	}
	if got := strings.Join(confOf(t, `{"extensions": {"opencode": {"models": {"roles": {"lead": "openai/z"}}}}}`).Referenced(), ","); got != "openai" {
		t.Errorf("a role alone: %s", got)
	}
	if cfg.DefaultProviderID() != "deepseek" || confOf(t, `{}`).DefaultProviderID() != "" || confOf(t, `{"extensions": {"opencode": {"models": {"default": ""}}}}`).DefaultProviderID() != "" {
		t.Error("default provider")
	}
	mem := `{"extensions": {"hindsight": {"llm": {"provider": "anthropic", "model": "m"}}, "opencode": {"models": {"default": "a/x"}}}}`
	if got := strings.Join(confOf(t, mem).Referenced(), ","); got != "a" {
		t.Errorf("the server never loads Memory's provider: %s", got)
	}
	if got := cfg.ProviderUsers("groq"); got != "small model, role reviewer" {
		t.Errorf("users: %s", got)
	}
	if got := strings.Join(confOf(t, `{"providers": {"d": {"models": {"flash": {"modelID": "d-flash"}}}}, "extensions": {"opencode": {"models": {"default": "d/flash#max", "small": "d/flash#low", "roles": {"r": "d/x#high", "s": "d/x"}}}}}`).ProviderModelIDs("d"), ","); got != "d-flash,x" {
		t.Errorf("variants: %q", got)
	}
	if got := strings.Join(confOf(t, `{"providers": {"d": {"models": {"flash": {"modelID": "d-flash"}}}}, "extensions": {"opencode": {"models": {"default": "d/flash", "small": "d/flash", "roles": {"r": "d/x", "s": "e/y"}}}}}`).ProviderModelIDs("d"), ","); got != "d-flash,x" {
		t.Errorf("model ids: %s", got)
	}
}

// The abox slot (models.abox) is a model like small: its provider's key is loaded, a logout names it, model show and
// doctor list it after small; ask's model is it, else the default model.
func TestTheAboxSlotIsAModelLikeSmall(t *testing.T) {
	cfg := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/m", "small": "groq/s", "abox": "moonshotai/k#high", "roles": {"builder": "groq/y"}}}}}`)
	if cfg.Models.Abox != "moonshotai/k#high" || cfg.Models.AskModel() != "moonshotai/k#high" {
		t.Errorf("abox %q ask %q", cfg.Models.Abox, cfg.Models.AskModel())
	}
	if got := strings.Join(cfg.Referenced(), ","); got != "deepseek,groq,moonshotai" {
		t.Errorf("referenced: %s", got)
	}
	if got := cfg.ProviderUsers("moonshotai"); got != "abox model" {
		t.Errorf("users: %s", got)
	}
	if got := strings.Join(cfg.ProviderModelIDs("moonshotai"), ","); got != "k" {
		t.Errorf("model ids: %s", got)
	}
	var kinds []string
	for _, m := range cfg.ModelsConfigured() {
		kinds = append(kinds, m.Kind+"="+m.Ref)
	}
	if got := strings.Join(kinds, " "); got != "default=deepseek/m small=groq/s abox=moonshotai/k#high role builder=groq/y" {
		t.Errorf("configured: %s", got)
	}
	unset := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/m"}}}}`)
	if unset.Models.Abox != "" || unset.Models.AskModel() != "deepseek/m" || (HarnessModels{}).AskModel() != "" {
		t.Errorf("unset: the default model answers: %q", unset.Models.AskModel())
	}
	for _, m := range unset.ModelsConfigured() {
		if m.Kind == "abox" {
			t.Error("an unset abox slot is not a configured model")
		}
	}
}

func TestEnvNamesComeFromTheCatalog(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	empty := confOf(t, `{}`)
	for id, want := range map[string]string{"deepseek": "DEEPSEEK_API_KEY", "google": "GOOGLE_API_KEY", "moonshotai": "MOONSHOT_API_KEY"} {
		if names, err := ProviderEnvNames(empty, cat, id); err != nil || strings.Join(names, ",") != want {
			t.Errorf("%s: %v %v", id, names, err)
		}
	}
	if names, err := ProviderEnvNames(confOf(t, `{"providers": {"deepseek": {"env": ["A_KEY", "B_KEY"]}}}`), cat, "deepseek"); err != nil || strings.Join(names, ",") != "A_KEY,B_KEY" {
		t.Errorf("the admin's env overrides and keeps every name: %v %v", names, err)
	}
	refusals := map[string]string{
		"github-copilot": "provider github-copilot reads GITHUB_TOKEN, a name that abox reserves. It cannot be used with one sealed key",
		"claude-agent":   "provider claude-agent has no API-key environment variable in the catalog, because it signs in another way. Set providers.claude-agent.env to give it one",
		"azure":          "provider azure needs more than an API key (Enter Azure Resource Name). It works with one key only when providers.azure.env is set",
		"nosuch":         "provider nosuch is not in the harness's catalog and has no env setting. Set providers.nosuch.env",
	}
	for id, want := range refusals {
		if _, err := ProviderEnvNames(empty, cat, id); err == nil || err.Error() != want {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := ProviderEnvNames(confOf(t, `{"providers": {"azure": {"env": ["AZURE_API_KEY"]}}}`), cat, "azure"); err != nil {
		t.Errorf("an override makes azure usable: %v", err)
	}
	if _, err := ProviderEnvNames(empty, &fixtureCatalog{t: t, missing: true}, "deepseek"); err == nil || !strings.Contains(err.Error(), "catalog is not available") {
		t.Errorf("a missing OpenCode says why: %v", err)
	}
}

func TestEndpointAndProbeStyle(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	empty := confOf(t, `{}`)
	if url, api := Endpoint(empty, cat, "deepseek"); url != "https://api.deepseek.com" || api != APIOpenAI {
		t.Errorf("catalog endpoint: %s %s", url, api)
	}
	if last := cat.asked[len(cat.asked)-1]; last != "catalog provider= online=false" {
		t.Errorf("the whole catalog is asked (one question for every provider): %s", last)
	}
	if url, _ := Endpoint(confOf(t, `{"providers": {"groq": {"settings": {"baseURL": "https://example.test/v1"}}}}`), cat, "groq"); url != "https://example.test/v1" {
		t.Errorf("a block's base URL wins: %s", url)
	}
	for _, id := range []string{"deepseek", "moonshotai", "groq", "zai"} {
		if !ProbeStyleOpenAI(empty, cat, id) {
			t.Errorf("%s is probed", id)
		}
	}
	if url, _ := Endpoint(empty, cat, "zai"); url != "https://api.z.ai/api/paas/v4" {
		t.Errorf("zai base URL: %s", url)
	}
	for _, id := range []string{"anthropic", "google", "azure", "nosuch"} {
		if ProbeStyleOpenAI(empty, cat, id) {
			t.Errorf("%s is not probed", id)
		}
	}
	if !ProbeStyleOpenAI(confOf(t, `{"providers": {"mine": {"settings": {"baseURL": "https://x.test"}, "env": ["MINE_KEY"]}}}`), cat, "mine") {
		t.Error("a custom provider is OpenAI-compatible")
	}
}

func TestEnvBodyAndCredentialLines(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	sealed := map[string]bool{"provider_deepseek": true}
	keys := Keys{Has: func(n string) bool { return sealed[n] }}
	cfg := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/flash", "small": "groq/s", "roles": {"builder": "moonshotai/k"}}}}}`)
	if body, _ := EnvBody(cfg, cat, keys); strings.Join(body, "\n") != "DEEPSEEK_API_KEY provider_deepseek" {
		t.Errorf("nothing for providers with no key: %q", body)
	}
	sealed["provider_groq"], sealed["provider_moonshotai"] = true, true
	if body, _ := EnvBody(cfg, cat, keys); strings.Join(body, "\n") != "DEEPSEEK_API_KEY provider_deepseek\nGROQ_API_KEY provider_groq\nMOONSHOT_API_KEY provider_moonshotai" {
		t.Errorf("map: %q", body)
	}
	if body, _ := EnvBody(confOf(t, `{"providers": {"groq": {"env": ["G1_KEY", "G2_KEY"]}}, "extensions": {"opencode": {"models": {"default": "groq/s"}}}}`), cat, keys); strings.Join(body, "\n") != "G1_KEY provider_groq\nG2_KEY provider_groq" {
		t.Errorf("an override with two names: %q", body)
	}
	if body, _ := EnvBody(confOf(t, `{"extensions": {"opencode": {"models": {"default": "github-copilot/x"}}}}`), cat, keys); len(body) != 0 {
		t.Errorf("an unsupported provider exports nothing: %q", body)
	}
	creds := "/c"
	if got := CredentialLines(CredentialPairs(cfg, keys, creds)); got != "LoadCredentialEncrypted=provider_deepseek:/c/abox-provider-deepseek.cred\nLoadCredentialEncrypted=provider_groq:/c/abox-provider-groq.cred\nLoadCredentialEncrypted=provider_moonshotai:/c/abox-provider-moonshotai.cred" {
		t.Errorf("credential lines: %s", got)
	}
	if CredentialLines(CredentialPairs(confOf(t, `{"extensions": {"opencode": {"models": {"default": "openai/x"}}}}`), keys, creds)) != "" {
		t.Error("a referenced provider with no key adds no line (systemd would refuse to start)")
	}
	// two providers that read one variable do not silently share a key
	sealed["provider_moonshotai-cn"] = true
	body, warnings := EnvBody(confOf(t, `{"extensions": {"opencode": {"models": {"default": "moonshotai/kimi-k2.6", "small": "moonshotai-cn/kimi-k2.6"}}}}`), cat, keys)
	if strings.Join(body, "\n") != "MOONSHOT_API_KEY provider_moonshotai" || len(warnings) != 1 ||
		!strings.Contains(warnings[0], "moonshotai-cn reads MOONSHOT_API_KEY, which the key of provider_moonshotai already uses") {
		t.Errorf("collision: %q %q", body, warnings)
	}
	body, _ = EnvBody(confOf(t, `{"providers": {"moonshotai-cn": {"env": ["MOONSHOT_CN_KEY"]}}, "extensions": {"opencode": {"models": {"default": "moonshotai/kimi-k2.6", "small": "moonshotai-cn/kimi-k2.6"}}}}`), cat, keys)
	if strings.Join(body, "\n") != "MOONSHOT_API_KEY provider_moonshotai\nMOONSHOT_CN_KEY provider_moonshotai-cn" {
		t.Errorf("an env override separates them: %q", body)
	}
}

func TestSeededConfig(t *testing.T) {
	if got := string(FormatCompact(SeededConfig("", "", "", "opencode"))); got != "{}\n" {
		t.Errorf("no seed: %s", got)
	}
	got := string(FormatCompact(SeededConfig(`{"providers":{"x":{}},"model":"a/b"}`, "openai/gpt", "groq/s", "opencode")))
	if got != "{\"providers\":{\"x\":{}},\"extensions\":{\"opencode\":{\"models\":{\"default\":\"openai/gpt\",\"small\":\"groq/s\"}}}}\n" {
		t.Errorf("seeds: %s", got)
	}
	// no harness: the models have no place, so the seed makes no extension for them
	got = string(FormatCompact(SeededConfig(`{"providers":{"x":{}},"model":"a/b"}`, "openai/gpt", "groq/s", "")))
	if got != "{\"providers\":{\"x\":{}}}\n" {
		t.Errorf("no harness: %s", got)
	}
}

func TestLookupModel(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	empty := confOf(t, `{}`)
	info := LookupModel(empty, cat, "deepseek/deepseek-flash")
	if string(info.JSON()) != "{\"found\":true,\"source\":\"catalog\",\"priced\":true,\"input\":0.15,\"output\":0.6,\"tools\":true,\"variants\":[\"none\",\"low\",\"high\",\"max\"]}\n" {
		t.Errorf("priced catalog model: %s", info.JSON())
	}
	if info.PriceText() != "$0.15 in / $0.6 out per 1M tokens" || len(info.Notes("deepseek/deepseek-flash")) != 0 {
		t.Errorf("price text %q notes %q", info.PriceText(), info.Notes("x"))
	}
	if fmt.Sprint(info.Context) != "1000000" {
		t.Errorf("the context window: %v", info.Context)
	}
	if info := LookupModel(confOf(t, `{"providers": {"mine": {"settings": {"baseURL": "https://m.test"}, "models": {"m1": {"cost": {"input": 1, "output": 2}, "limit": {"context": 8192}}}}}}`), cat, "mine/m1"); fmt.Sprint(info.Context) != "8192" {
		t.Errorf("a custom model's context window: %v", info.Context)
	}
	if info := LookupModel(empty, cat, "groq/openai/gpt-oss-20b"); info.Found == nil || !*info.Found || !info.Priced {
		t.Errorf("a model id with slashes is found whole: %s", info.JSON())
	}
	info = LookupModel(empty, cat, "groq/allam-2-7b")
	if info.Priced || info.Tools == nil || *info.Tools ||
		strings.Join(info.Notes("groq/allam-2-7b"), "\n") != "warning: groq/allam-2-7b has no price; its cost counts as $0 and the cost limits do not apply.\nwarning: groq/allam-2-7b reports no tool use. The agents depend on tools and may not work with it." {
		t.Errorf("unpriced, no tools: %s %q", info.JSON(), info.Notes("groq/allam-2-7b"))
	}
	info = LookupModel(empty, cat, "groq/nope")
	if info.Found == nil || *info.Found || !strings.Contains(strings.Join(info.Models, ","), "allam-2-7b") ||
		!strings.HasPrefix(info.NotFoundText("groq/nope"), "model nope was not found for provider groq (some of its models:") {
		t.Errorf("a missing model lists the provider's models: %s %s", info.JSON(), info.NotFoundText("groq/nope"))
	}
	if info := LookupModel(empty, cat, "nosuch/x"); string(info.JSON()) != "{\"found\":false,\"source\":\"catalog\",\"provider_known\":false,\"priced\":false,\"tools\":null,\"models\":[]}\n" ||
		info.NotFoundText("nosuch/x") != "provider nosuch is not in the harness's catalog, and providers has no models listed for it" {
		t.Errorf("an unknown provider: %s", info.JSON())
	}
	if info := LookupModel(empty, &fixtureCatalog{t: t, missing: true}, "deepseek/deepseek-flash"); string(info.JSON()) != "{\"found\":null,\"source\":\"unknown\",\"priced\":false,\"tools\":null}\n" || info.PriceText() != "not checked" {
		t.Errorf("no catalog is not checked: %s", info.JSON())
	}
	blk := confOf(t, `{"providers": {"deepseek": {"models": {"flash": {"modelID": "deepseek-flash"}}}, "mine": {"settings": {"baseURL": "https://m.test"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1", "cost": {"input": 2, "output": 8}}, "m2": {"modelID": "m-2"}}}}}`)
	if info := LookupModel(blk, cat, "deepseek/flash"); string(info.JSON()) != "{\"found\":true,\"source\":\"custom\",\"priced\":true,\"input\":0.15,\"output\":0.6,\"tools\":true,\"variants\":[\"none\",\"low\",\"high\",\"max\"]}\n" {
		t.Errorf("a catalog provider prices a model its block only renames: %s", info.JSON())
	}
	if info := LookupModel(blk, cat, "mine/m1"); string(info.JSON()) != "{\"found\":true,\"source\":\"custom\",\"priced\":true,\"input\":2,\"output\":8,\"tools\":null}\n" {
		t.Errorf("a custom model with a price: %s", info.JSON())
	}
	if info := LookupModel(blk, cat, "mine/m-2"); string(info.JSON()) != "{\"found\":true,\"source\":\"custom\",\"priced\":false,\"tools\":null}\n" {
		t.Errorf("a custom model without a price: %s", info.JSON())
	}
	if info := LookupModel(blk, cat, "mine/m3"); string(info.JSON()) != "{\"found\":false,\"source\":\"custom\",\"priced\":false,\"tools\":null,\"models\":[\"m1\",\"m2\"]}\n" {
		t.Errorf("a model a custom provider does not list: %s", info.JSON())
	}
	if info := LookupModel(empty, cat, "groq/openai/gpt-oss-120b"); info.Found == nil || !*info.Found || !info.Priced || info.Source != "catalog" {
		t.Errorf("a model only the current catalog knows: %s", info.JSON())
	}
	info = LookupModel(empty, &fixtureCatalog{t: t, failOnline: true}, "groq/openai/gpt-oss-120b")
	if !info.OnlineFailed || !strings.Contains(info.NotFoundText("groq/openai/gpt-oss-120b"), "the current catalog could not be fetched") ||
		!strings.Contains(info.NotFoundText("groq/openai/gpt-oss-120b"), "add it under providers.groq.models") {
		t.Errorf("unreachable: %s %s", info.JSON(), info.NotFoundText("groq/openai/gpt-oss-120b"))
	}
	if info := LookupModel(empty, cat, "groq/definitely-not-a-model"); info.Found == nil || *info.Found || info.OnlineFailed {
		t.Errorf("a typo is not found, online or not: %s", info.JSON())
	}
	if !ValidModelRef("groq/openai/x") || ValidModelRef("groq") || ValidModelRef("Groq/x") || ValidModelRef("groq/") {
		t.Error("model_ref_valid")
	}
}

// agentd's and the cycle's lines hold every harness's keys (the close's code-box review): the default's models and
// another harness's own, each credential once, so a run on either is redacted by its key's value; a harness's own unit
// keeps its own models' (CredentialPairs of ForHarness).
func TestAgentdLoadsEveryHarnesssKeys(t *testing.T) {
	sealed := map[string]bool{"provider_deepseek": true, "provider_anthropic": true, "provider_groq": true}
	keys := Keys{Has: func(n string) bool { return sealed[n] }}
	cfg := confOf(t, `{"harness": "opencode", "extensions": {"opencode": {"models": {"default": "deepseek/x", "small": "groq/s"}},
		"claude-code": {"models": {"default": "anthropic/y", "small": "deepseek/z"}}}}`)
	if got := cfg.HeldHarnesses(); strings.Join(got, " ") != "opencode claude-code" {
		t.Errorf("held: %v", got)
	}
	if got := CredentialLines(CredentialPairsOfAll(cfg, keys, "/c")); got != "LoadCredentialEncrypted=provider_deepseek:/c/abox-provider-deepseek.cred\n"+
		"LoadCredentialEncrypted=provider_groq:/c/abox-provider-groq.cred\nLoadCredentialEncrypted=provider_anthropic:/c/abox-provider-anthropic.cred" {
		t.Errorf("agentd's lines:\n%s", got)
	}
	if got := CredentialLines(CredentialPairs(cfg.ForHarness("claude-code"), keys, "/c")); strings.Contains(got, "groq") || !strings.Contains(got, "anthropic") {
		t.Errorf("claude-code's own:\n%s", got)
	}
	bare := confOf(t, `{"extensions": {"opencode": {"models": {"default": "deepseek/x"}}}}`)
	if got := CredentialLines(CredentialPairsOfAll(bare, keys, "/c")); got != "LoadCredentialEncrypted=provider_deepseek:/c/abox-provider-deepseek.cred" {
		t.Errorf("one harness:\n%s", got)
	}
}
