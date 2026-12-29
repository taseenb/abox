package box

import (
	"fmt"
	"slices"
	"strings"
)

// Models: what a `provider/model` reference means and costs, from the harness's catalog or a providers block.

// ModelCostNotice: an extension's model spends, abox does not count it (tests/docs.test.sh quotes Memory's).
func ModelCostNotice(name string) string { return name + " costs are not included in the totals." }

// SplitModelRef splits at the first slash: the model id may contain slashes (`groq/openai/gpt-oss-20b`).
func SplitModelRef(ref string) (string, string) {
	if p, m, ok := strings.Cut(ref, "/"); ok {
		return p, m
	}
	return ref, ref
}

func ParseModelRef(ref string) (provider, model, variant string, ok bool) {
	if !modelRef.MatchString(ref) {
		return "", "", "", false
	}
	base, variant, _ := strings.Cut(ref, "#")
	provider, model, _ = strings.Cut(base, "/")
	return provider, model, variant, true
}

// StripVariant is the reference without its `#variant`, which names the model itself.
func StripVariant(ref string) string {
	base, _, _ := strings.Cut(ref, "#")
	return base
}

func ValidModelRef(ref string) bool {
	p, _, _, ok := ParseModelRef(ref)
	return ok && ValidProviderID(p)
}

type ModelInfo struct {
	Found           *bool
	Source          string
	ProviderUnknown bool
	Priced          bool
	Input, Output   any
	HasCost         bool
	Tools           *bool
	Models          []string
	OnlineFailed    bool
	Variants        []string
	Context         any
}

func ptr(b bool) *bool { return &b }

func (i ModelInfo) JSON() []byte {
	o := NewObject()
	if i.Found == nil {
		o.Set("found", nil)
	} else {
		o.Set("found", *i.Found)
	}
	o.Set("source", i.Source)
	if i.ProviderUnknown {
		o.Set("provider_known", false)
	}
	o.Set("priced", i.Priced)
	if i.HasCost {
		o.Set("input", i.Input)
		o.Set("output", i.Output)
	}
	if i.Tools == nil {
		o.Set("tools", nil)
	} else {
		o.Set("tools", *i.Tools)
	}
	if i.Variants != nil {
		variants := []any{}
		for _, v := range i.Variants {
			variants = append(variants, v)
		}
		o.Set("variants", variants)
	}
	if i.Models != nil {
		models := []any{}
		for _, m := range i.Models {
			models = append(models, m)
		}
		o.Set("models", models)
	}
	if i.OnlineFailed {
		o.Set("online_failed", true)
	}
	return FormatCompact(o)
}

func first12(list []string) []string {
	if len(list) > 12 {
		return list[:12]
	}
	return list
}

// LookupModel: a block listing the model wins (its price too); else the catalog, then the current one once.
func LookupModel(c *Config, cat Catalog, ref string) ModelInfo {
	return lookupModel(c, cat, ref, false)
}

// ModelMissing: why catalog cat, with c's providers, lacks model ref ("" when it has it); checked is false when no
// catalog could tell (the box checks it when it starts). The one lookup of a harness's model wherever it is given: the
// CLI's question, --model and --set models.default, the install's, and ext.add's plan.
func ModelMissing(c *Config, cat Catalog, ref string) (why string, checked bool) {
	info := LookupModel(c, cat, ref)
	switch {
	case info.Found == nil:
		return "", false
	case *info.Found:
		return "", true
	}
	return info.NotFoundText(ref), true
}

func lookupModel(c *Config, cat Catalog, ref string, current bool) ModelInfo {
	id, model := SplitModelRef(StripVariant(ref))
	fromBlock := false
	if block, _ := c.provider(id); len(block.Models) > 0 {
		var entry Model
		found := false
		for _, m := range block.Models {
			if m.ID == model || m.Value.ModelID == model {
				entry, found = m.Value, true
				break
			}
		}
		if !found {
			keys := []string{}
			for _, m := range block.Models {
				keys = append(keys, m.ID)
			}
			slices.Sort(keys)
			return ModelInfo{Found: ptr(false), Source: "custom", Models: first12(keys)}
		}
		in, out := entry.Cost.Input.value(), entry.Cost.Output.value()
		if in != nil && out != nil {
			return ModelInfo{Found: ptr(true), Source: "custom", Priced: true, Input: in, Output: out, HasCost: true,
				Context: entry.Limit.Context.value()}
		}
		fromBlock = true
		if entry.ModelID != "" {
			model = entry.ModelID
		}
		if !CatalogKnows(cat, id) {
			return ModelInfo{Found: ptr(true), Source: "custom"}
		}
	}
	entry, models, ok := askProvider(cat, id, current)
	if !ok {
		return ModelInfo{Source: "unknown"}
	}
	if entry == nil {
		return ModelInfo{Found: ptr(false), Source: "catalog", ProviderUnknown: true, Models: []string{}}
	}
	if _, err := ProviderEnvNames(c, cat, id); err != nil {
		return ModelInfo{Source: "unknown"} // abox cannot run it with one key: the caller says why
	}
	info := modelFromList(models, id, model, fromBlock)
	if info.Found != nil && !*info.Found && !current {
		if _, more, ok := askProvider(cat, id, true); ok {
			info = modelFromList(more, id, model, fromBlock)
		} else {
			info.OnlineFailed = true
		}
	}
	return info
}

func modelFromList(list []HarnessModel, id, model string, fromBlock bool) ModelInfo {
	var ms []HarnessModel
	for _, m := range list {
		if m.Provider == id {
			ms = append(ms, m)
		}
	}
	var hit *HarnessModel
	for i := range ms {
		if ms[i].ID == model {
			hit = &ms[i]
			break
		}
	}
	if hit == nil {
		if fromBlock {
			return ModelInfo{Found: ptr(true), Source: "custom"}
		}
		ids := []string{}
		for _, m := range ms {
			ids = append(ids, m.ID)
		}
		return ModelInfo{Found: ptr(false), Source: "catalog", Models: first12(ids)}
	}
	source := "catalog"
	if fromBlock {
		source = "custom"
	}
	info := ModelInfo{Found: ptr(true), Source: source, HasCost: true, Context: numValue(hit.Context), Tools: hit.Tools}
	if hit.Price != nil {
		info.Priced, info.Input, info.Output = true, hit.Price.Input, hit.Price.Output
	}
	if hit.Variants != nil {
		info.Variants = append([]string{}, hit.Variants...)
	}
	return info
}

type VariantCheck struct {
	Problem   string
	Unchecked bool
	Variants  []string
}

// CheckVariant checks a reference's `#variant` against the catalog, then once the current one (the bundled one lags).
func CheckVariant(c *Config, cat Catalog, ref string, info ModelInfo) VariantCheck {
	_, _, variant, ok := ParseModelRef(ref)
	if !ok || variant == "" || (info.Found != nil && !*info.Found) {
		return VariantCheck{}
	}
	if info.Found == nil {
		return VariantCheck{Unchecked: true}
	}
	base := StripVariant(ref)
	provider, model := SplitModelRef(base)
	if info.Variants == nil {
		if entry, _, listed := askProvider(cat, provider, false); listed && entry == nil {
			return VariantCheck{Problem: fmt.Sprintf("provider %s is not in the harness's catalog, so its models have no variants. Use %s without #%s",
				provider, base, variant)}
		}
		// a block that prices a catalog model is answered without the catalog, under the block's modelID
		catalogModel := provider + "/" + c.blockModelID(provider, model)
		if fromCatalog := lookupModel(&Config{}, cat, catalogModel, false); fromCatalog.Found != nil && *fromCatalog.Found && fromCatalog.Variants != nil {
			info = fromCatalog
		} else {
			return VariantCheck{Unchecked: true}
		}
	}
	if slices.Contains(info.Variants, variant) {
		return VariantCheck{Variants: info.Variants}
	}
	current := lookupModel(c, cat, ref, true)
	if current.Found == nil {
		// the current catalog could not be asked: the bundled list may lag, so nothing was proven
		return VariantCheck{Unchecked: true, Variants: info.Variants}
	}
	if *current.Found && current.Variants != nil {
		if slices.Contains(current.Variants, variant) {
			return VariantCheck{Variants: current.Variants}
		}
		info = current
	}
	if len(info.Variants) == 0 {
		return VariantCheck{Problem: fmt.Sprintf("model %s has no variants. Use %s without #%s", base, base, variant), Variants: info.Variants}
	}
	return VariantCheck{Problem: fmt.Sprintf("model %s has no variant %s (its variants: %s)", base, variant, strings.Join(info.Variants, ", ")),
		Variants: info.Variants}
}

func (i ModelInfo) PriceText() string {
	switch {
	case i.Found != nil && *i.Found && i.Priced:
		return fmt.Sprintf("$%s in / $%s out per 1M tokens", interpolate(i.Input), interpolate(i.Output))
	case i.Found != nil && *i.Found:
		return "no price"
	case i.Found == nil:
		return "not checked"
	}
	return "not found"
}

// Notes warns about a model abox accepts anyway: no price (cost limits cannot stop it), no tool use.
func (i ModelInfo) Notes(ref string) []string {
	var notes []string
	if i.Found != nil && *i.Found && !i.Priced {
		notes = append(notes, fmt.Sprintf("warning: %s has no price; its cost counts as $0 and the cost limits do not apply.", ref))
	}
	if i.Found != nil && *i.Found && i.Tools != nil && !*i.Tools {
		notes = append(notes, fmt.Sprintf("warning: %s reports no tool use. The agents depend on tools and may not work with it.", ref))
	}
	return notes
}

func (i ModelInfo) NotFoundText(ref string) string {
	id, model := SplitModelRef(StripVariant(ref))
	if i.ProviderUnknown {
		return fmt.Sprintf("provider %s is not in the harness's catalog, and providers has no models listed for it", id)
	}
	text := fmt.Sprintf("model %s was not found for provider %s", model, id)
	if len(i.Models) > 0 && strings.Join(i.Models, ", ") != "" {
		text += fmt.Sprintf(" (some of its models: %s)", strings.Join(i.Models, ", "))
	}
	if i.OnlineFailed {
		text += fmt.Sprintf(". It is not in the harness's offline catalog, and the current catalog could not be fetched to check newer models. To use it anyway, add it under providers.%s.models", id)
	}
	return text
}
