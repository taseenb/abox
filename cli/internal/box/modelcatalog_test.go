package box

import (
	"bytes"
	"strings"
	"testing"
)

func buildFixture(t *testing.T) *ModelCatalog {
	t.Helper()
	got, _ := (&fixtureCatalog{t: t}).Ask(CatalogQuery{})
	return BuildCatalog(got, "2026-11-17T00:00:00Z")
}

func (c *ModelCatalog) provider(id string) *CatalogProvider {
	for i := range c.Providers {
		if c.Providers[i].ID == id {
			return &c.Providers[i]
		}
	}
	return nil
}

func (c *ModelCatalog) model(ref string) *CatalogModel {
	for i := range c.Models {
		if c.Models[i].Ref == ref {
			return &c.Models[i]
		}
	}
	return nil
}

func TestBuildCatalog(t *testing.T) {
	c := buildFixture(t)
	if c.V != CatalogVersion || c.Source != CatalogBundled || c.BuiltAt != "2026-11-17T00:00:00Z" {
		t.Errorf("%+v", c)
	}
	if len(c.Models) != 9 {
		t.Fatalf("%d models, want the fixture's 9", len(c.Models))
	}
	m := c.model("deepseek/deepseek-flash")
	if m == nil || m.Name != "DeepSeek V4.1 Flash" || m.Cost == nil || interpolate(m.Cost.Input) != "0.15" ||
		interpolate(m.Cost.Output) != "0.6" || interpolate(m.Context) != "1000000" || interpolate(m.Output) != "65536" ||
		m.Tools == nil || !*m.Tools || strings.Join(m.Variants, ",") != "none,low,high,max" {
		t.Errorf("deepseek-flash: %+v", m)
	}
	if m := c.model("groq/allam-2-7b"); m == nil || m.Cost != nil || m.Tools == nil || *m.Tools {
		t.Errorf("allam: %+v", m)
	}
	if c.model("groq/openai/gpt-oss-20b") == nil {
		t.Error("no groq/openai/gpt-oss-20b")
	}
	for id, want := range map[string]struct{ oneKey, openAI bool }{
		"deepseek":       {true, true},
		"anthropic":      {true, false},  // its own API: the probe cannot test it
		"openai":         {true, true},   // openai/responses is OpenAI-style
		"azure":          {false, false}, // asks for a resource name besides the key; no base URL
		"github-copilot": {false, false}, // GITHUB_TOKEN is reserved
		"claude-agent":   {false, false}, // signs in another way
	} {
		p := c.provider(id)
		if p == nil || p.OneKey != want.oneKey || p.OpenAIStyle != want.openAI || p.UsedBy == nil || p.EnvNames == nil {
			t.Errorf("%s: %+v, want one_key %v openai_style %v", id, p, want.oneKey, want.openAI)
		}
	}
	if p := c.provider("google"); p == nil || p.Name != "Google" || strings.Join(p.EnvNames, ",") != "GOOGLE_API_KEY,GOOGLE_GENERATIVE_AI_API_KEY,GEMINI_API_KEY" {
		t.Errorf("google: %+v", p)
	}
}

func TestAKeptCatalogReadsBack(t *testing.T) {
	c := buildFixture(t)
	data, err := c.Format()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseModelCatalog(data)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := back.Format()
	if !bytes.Equal(data, again) {
		t.Errorf("not the same:\n%s\n%s", data, again)
	}
	for _, bad := range []string{``, `{}`, `{"v":2,"providers":[],"models":[]}`, `{"v":1}`, `[]`} {
		if _, err := ParseModelCatalog([]byte(bad)); err == nil {
			t.Errorf("%q read as a catalog", bad)
		}
	}
}

func TestTheOverlay(t *testing.T) {
	c := buildFixture(t)
	cfg := cfgOf(t, `{
	  "providers": {
	    "acme": {
	      "settings": {
	        "baseURL": "https://llm.acme.test/v1"
	      },
	      "env": [
	        "ACME_API_KEY"
	      ],
	      "models": {
	        "big": {
	          "name": "Acme Big",
	          "cost": {
	            "input": 1,
	            "output": 2
	          },
	          "limit": {
	            "context": 8192
	          }
	        }
	      }
	    },
	    "groq": {
	      "models": {
	        "oss": {
	          "modelID": "openai/gpt-oss-20b"
	        }
	      }
	    },
	    "anthropic": {
	      "settings": {
	        "baseURL": "https://proxy.test/v1"
	      }
	    }
	  },
	  "extensions": {
	    "opencode": {
	      "models": {
	        "default": "deepseek/deepseek-flash",
	        "roles": {
	          "lead": "anthropic/claude-haiku-5-5"
	        }
	      }
	    }
	  }
	}`)
	has := func(id string) bool { return id == "deepseek" || id == "acme" }
	users := func(id string) []string {
		if u := ConfigFrom(cfg).ProviderUsers(id); u != "" {
			return strings.Split(u, ", ")
		}
		return nil
	}
	c.Overlay(ConfigFrom(cfg), CatalogQuery{}, has, users)
	if p := c.provider("deepseek"); p == nil || !p.KeySealed || !p.Testable || strings.Join(p.UsedBy, ",") != "default model" {
		t.Errorf("deepseek: %+v", p)
	}
	if p := c.provider("anthropic"); p == nil || p.KeySealed || !p.Testable || strings.Join(p.UsedBy, ",") != "role lead" {
		t.Errorf("anthropic: %+v", p)
	}
	signIn := cfgOf(t, `{"extensions": {"claude-code": {}}}`)
	sc := buildFixture(t)
	sc.Overlay(ConfigFrom(signIn), CatalogQuery{}, func(string) bool { return false }, func(string) []string { return nil })
	if p := sc.provider("anthropic"); !ConfigFrom(signIn).SignIn("anthropic") || p == nil || !p.SignIn {
		t.Errorf("anthropic on the sign-in: %+v", p)
	}
	if p := c.provider("google"); p == nil || p.Testable || p.UsedBy == nil || len(p.UsedBy) != 0 {
		t.Errorf("google: %+v", p)
	}
	acme := c.provider("acme")
	if acme == nil || !acme.Custom || !acme.OneKey || !acme.Testable || !acme.KeySealed {
		t.Errorf("acme: %+v", acme)
	}
	if m := c.model("acme/big"); m == nil || m.Name != "Acme Big" || m.Cost == nil || interpolate(m.Cost.Output) != "2" ||
		interpolate(m.Context) != "8192" || m.Output != nil || m.Tools != nil {
		t.Errorf("acme/big: %+v", m)
	}
	var groq []string
	for _, m := range c.Models {
		if m.Provider == "groq" {
			groq = append(groq, m.Ref)
		}
	}
	if strings.Join(groq, " ") != "groq/oss" {
		t.Errorf("groq's models: %v", groq)
	}
	if m := c.model("groq/oss"); m == nil || m.Name != "GPT OSS 20B" || m.Cost == nil || interpolate(m.Cost.Input) != "0.075" {
		t.Errorf("groq/oss: %+v", m)
	}
	// a block's key other than its modelID: the entry keeps the key and carries the modelID's reference
	if m := c.model("groq/oss"); m == nil || strings.Join(m.Also, " ") != "groq/openai/gpt-oss-20b" {
		t.Errorf("groq/oss's other reference: %+v", m)
	}
	if info := LookupModel(ConfigFrom(cfg), &fixtureCatalog{t: t}, "groq/openai/gpt-oss-20b"); info.Found == nil || !*info.Found {
		t.Errorf("the other reference does not resolve: %+v", info)
	}
	if m := c.model("acme/big"); m == nil || m.Also != nil {
		t.Errorf("acme/big has no other reference: %+v", m)
	}
	if data, err := buildFixture(t).Format(); err != nil || strings.Contains(string(data), `"also"`) {
		t.Errorf("a kept catalog with also: %v", err)
	}
	if !c.Only("deepseek") || len(c.Providers) != 1 || len(c.Models) != 2 {
		t.Errorf("only deepseek: %d providers, %d models", len(c.Providers), len(c.Models))
	}
	if c.Only("nobody") {
		t.Error("a provider the catalog does not have")
	}
}

// A page answers a question: a block's models join its first page only, and only those its query names.
func TestTheOverlayOfAPage(t *testing.T) {
	cfg := cfgOf(t, `{"providers": {"acme": {"settings": {"baseURL": "https://acme.test/v1"}, "models": {"big": {"name": "Acme Big"}, "small": {}}}}}`)
	none := func(string) bool { return false }
	users := func(string) []string { return nil }
	refs := func(q CatalogQuery) []string {
		c := buildFixture(t)
		c.Overlay(ConfigFrom(cfg), q, none, users)
		var out []string
		for _, m := range c.Models {
			if m.Provider == "acme" {
				out = append(out, m.Ref)
			}
		}
		return out
	}
	for _, c := range []struct {
		q    CatalogQuery
		want string
	}{
		{CatalogQuery{}, "acme/big acme/small"},
		{CatalogQuery{Query: "BIG"}, "acme/big"},
		{CatalogQuery{Query: "nothing"}, ""},
		{CatalogQuery{Cursor: "50"}, ""},
		{CatalogQuery{Provider: "deepseek"}, ""},
		{CatalogQuery{Provider: "acme", Query: "acme"}, "acme/big acme/small"},
	} {
		if got := strings.Join(refs(c.q), " "); got != c.want {
			t.Errorf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
}
