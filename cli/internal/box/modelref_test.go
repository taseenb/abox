package box

import (
	"reflect"
	"strings"
	"testing"
)

func TestTheModelReferenceGrammar(t *testing.T) {
	for _, c := range []struct {
		ref, provider, model, variant string
		ok                            bool
	}{
		{"deepseek/deepseek-flash", "deepseek", "deepseek-flash", "", true},
		{"deepseek/deepseek-flash#max", "deepseek", "deepseek-flash", "max", true},
		{"groq/openai/gpt-oss-120b#high", "groq", "openai/gpt-oss-120b", "high", true},
		{"a/b#x#y", "", "", "", false},
		{"a/b#", "", "", "", false},
		{"a/#x", "", "", "", false},
		{"#x/b", "", "", "", false},
		{"a#x/b", "", "", "", false},
		{"a/b##x", "", "", "", false},
		{"a/b#max x", "", "", "", false},
		{"a/b#max ", "", "", "", false},
		{"a/b c", "", "", "", false},
		{"a//b", "", "", "", false},
		{"/b", "", "", "", false},
		{"nope", "", "", "", false},
		{"", "", "", "", false},
	} {
		p, m, v, ok := ParseModelRef(c.ref)
		if ok != c.ok || p != c.provider || m != c.model || v != c.variant {
			t.Errorf("ParseModelRef(%q) = %q %q %q %v", c.ref, p, m, v, ok)
		}
		if got := ValidModelRef(c.ref); got != c.ok {
			t.Errorf("ValidModelRef(%q) = %v", c.ref, got)
		}
	}
	// the provider half is still a provider id: the grammar alone would take it
	if ValidModelRef("Bad_Id/x#max") || ValidModelRef("Bad_Id/x") {
		t.Error("a provider id that is not one passed")
	}
	for ref, want := range map[string]string{"a/b#x": "a/b", "a/b": "a/b", "g/o/m#high": "g/o/m", "nope": "nope"} {
		if got := StripVariant(ref); got != want {
			t.Errorf("StripVariant(%q) = %q", ref, got)
		}
	}
}

func TestLookupModelReportsTheVariants(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	empty := confOf(t, `{}`)
	info := LookupModel(empty, cat, "deepseek/deepseek-flash#max")
	if info.Found == nil || !*info.Found || !info.Priced || !reflect.DeepEqual(info.Variants, []string{"none", "low", "high", "max"}) {
		t.Errorf("a variant ref finds its base: %s %q", info.JSON(), info.Variants)
	}
	if !strings.Contains(string(info.JSON()), `"variants":["none","low","high","max"]`) {
		t.Errorf("the JSON carries the variants: %s", info.JSON())
	}
	if info := LookupModel(empty, cat, "deepseek/deepseek-v4-pro"); info.Variants != nil || strings.Contains(string(info.JSON()), "variants") {
		t.Errorf("an answer without a variant list says nothing about variants: %s", info.JSON())
	}
	if info := LookupModel(empty, cat, "groq/nope#max"); info.Found == nil || *info.Found || info.NotFoundText("groq/nope#max") == "" ||
		!strings.HasPrefix(info.NotFoundText("groq/nope#max"), "model nope was not found for provider groq") {
		t.Errorf("a missing model is named without its variant: %q", info.NotFoundText("groq/nope#max"))
	}
	if info := LookupModel(empty, cat, "groq/openai/gpt-oss-120b#high"); info.Found == nil || !*info.Found ||
		!reflect.DeepEqual(info.Variants, []string{"low", "medium", "high"}) {
		t.Errorf("a variant of a model the current catalogue knows: %s", info.JSON())
	}
	blk := confOf(t, `{"providers": {"deepseek": {"models": {"flash": {"modelID": "deepseek-flash"}}}, "mine": {"settings": {"baseURL": "https://m.test"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1", "cost": {"input": 2, "output": 8}}}}}}`)
	if info := LookupModel(blk, cat, "deepseek/flash#high"); info.Found == nil || !*info.Found || info.Source != "custom" ||
		!reflect.DeepEqual(info.Variants, []string{"none", "low", "high", "max"}) {
		t.Errorf("a block that renames a catalogue model has the catalogue's variants: %s", info.JSON())
	}
	if info := LookupModel(blk, cat, "mine/m1#max"); info.Found == nil || !*info.Found || info.Variants != nil {
		t.Errorf("a custom model is found by its key, and has no variant list: %s", info.JSON())
	}
}

type variantCatalog struct {
	offline, online string
	asks            *int // the current catalogue's
}

func (c variantCatalog) Ask(q CatalogQuery) (*HarnessCatalog, bool) {
	text := c.offline
	if q.Online {
		text = c.online
		if c.asks != nil {
			*c.asks++
		}
	}
	models, err := ParseHarnessCatalog([]byte(`{"providers":[{"id":"p","name":"P","key":{"env":["P_API_KEY"],"sealed":false},"custom":false}],"models":` + text + `,"next":null}`))
	return models, err == nil
}

func TestCheckVariant(t *testing.T) {
	cat := &fixtureCatalog{t: t}
	empty := confOf(t, `{}`)
	check := func(cfg *Config, cat Catalog, ref string) VariantCheck {
		return CheckVariant(cfg, cat, ref, LookupModel(cfg, cat, ref))
	}
	if c := check(empty, cat, "deepseek/deepseek-flash#max"); c.Problem != "" || c.Unchecked || !reflect.DeepEqual(c.Variants, []string{"none", "low", "high", "max"}) {
		t.Errorf("a listed variant: %+v", c)
	}
	if c := check(empty, cat, "deepseek/deepseek-flash"); c.Problem != "" || c.Unchecked || c.Variants != nil {
		t.Errorf("no variant asks nothing: %+v", c)
	}
	if c := check(empty, cat, "deepseek/deepseek-flash#nope"); c.Problem != "model deepseek/deepseek-flash has no variant nope (its variants: none, low, high, max)" {
		t.Errorf("an unknown variant: %+v", c)
	}
	if c := check(empty, cat, "deepseek/deepseek-v4-pro#max"); c.Problem != "" || !c.Unchecked {
		t.Errorf("a model whose answer has no variant list is checked when the server starts: %+v", c)
	}
	if c := check(empty, &fixtureCatalog{t: t, missing: true}, "deepseek/deepseek-flash#max"); c.Problem != "" || !c.Unchecked {
		t.Errorf("no catalogue: %+v", c)
	}
	blk := confOf(t, `{"providers": {"mine": {"settings": {"baseURL": "https://m.test"}, "env": ["MINE_KEY"], "models": {"m1": {"modelID": "m-1", "cost": {"input": 2, "output": 8}}, "m2": {"modelID": "m-2"}}}}}`)
	for _, ref := range []string{"mine/m1#max", "mine/m2#max"} {
		if c := check(blk, cat, ref); c.Problem != "provider mine is not in the harness's catalog, so its models have no variants. Use "+StripVariant(ref)+" without #max" {
			t.Errorf("a custom provider's model %s: %+v", ref, c)
		}
	}
	priced := confOf(t, `{"providers": {"deepseek": {"models": {"fast": {"modelID": "deepseek-flash", "cost": {"input": 1, "output": 2}}}}}}`)
	if c := check(priced, cat, "deepseek/fast#nope"); c.Problem != "model deepseek/fast has no variant nope (its variants: none, low, high, max)" {
		t.Errorf("a priced block's unknown variant: %+v", c)
	}
	if c := check(priced, cat, "deepseek/fast#max"); c.Problem != "" || c.Unchecked {
		t.Errorf("a priced block's known variant: %+v", c)
	}
	lag := variantCatalog{
		offline: `[{"provider":"p","id":"m","name":"m","variants":["low"],"price":{"input":1,"output":2}}]`,
		online:  `[{"provider":"p","id":"m","name":"m","variants":["low","max"],"price":{"input":1,"output":2}}]`,
	}
	if c := check(empty, lag, "p/m#max"); c.Problem != "" || !reflect.DeepEqual(c.Variants, []string{"low", "max"}) {
		t.Errorf("a variant the current catalogue lists: %+v", c)
	}
	if c := check(empty, lag, "p/m#nope"); c.Problem != "model p/m has no variant nope (its variants: low, max)" {
		t.Errorf("a variant neither lists: %+v", c)
	}
	asks := 0
	gone := variantCatalog{offline: `[{"provider":"p","id":"m","name":"m","variants":["low"]}]`, online: `[]`, asks: &asks}
	if c := check(empty, gone, "p/m#max"); c.Problem != "model p/m has no variant max (its variants: low)" || asks != 1 {
		t.Errorf("a model the current catalogue dropped: %+v, asked %d times", c, asks)
	}
	// the current catalogue cannot be asked: the bundled list may lag, so it is not a refusal
	offline := variantCatalog{offline: `[{"provider":"p","id":"m","name":"m","variants":["low"]}]`, online: `not json`}
	if c := check(empty, offline, "p/m#xhigh"); c.Problem != "" || !c.Unchecked {
		t.Errorf("an unreachable current catalogue: %+v", c)
	}
	none := variantCatalog{offline: `[{"provider":"p","id":"m","name":"m","variants":[]}]`, online: `[{"provider":"p","id":"m","name":"m","variants":[]}]`}
	if c := check(empty, none, "p/m#max"); c.Problem != "model p/m has no variants. Use p/m without #max" {
		t.Errorf("a model with no variants: %+v", c)
	}
}

// ModelMissing is the one lookup of a harness's model wherever it is given: why its catalog lacks the
// model, "" when it has it; not checked when no catalog answers (the box checks it when it starts).
func TestModelMissingSaysWhyACatalogLacksAModel(t *testing.T) {
	empty := confOf(t, `{}`)
	if why, checked := ModelMissing(empty, &fixtureCatalog{t: t}, "deepseek/deepseek-flash"); why != "" || !checked {
		t.Errorf("a model on the catalog: %q, checked %v", why, checked)
	}
	if why, checked := ModelMissing(empty, &fixtureCatalog{t: t}, "groq/nope#max"); !checked ||
		why != LookupModel(empty, &fixtureCatalog{t: t}, "groq/nope#max").NotFoundText("groq/nope#max") ||
		!strings.HasPrefix(why, "model nope was not found for provider groq") {
		t.Errorf("a model the catalog lacks: %q, checked %v", why, checked)
	}
	if why, checked := ModelMissing(empty, &fixtureCatalog{t: t, missing: true}, "deepseek/nope"); why != "" || checked {
		t.Errorf("no catalog: %q, checked %v", why, checked)
	}
}
