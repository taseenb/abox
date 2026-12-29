package box

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// The catalog: what the harness's `catalog` export lists (the core has no catalog logic), with Overlay's box view.

const CatalogVersion = 1

const CatalogBundled = "bundled"

// CatalogQuery is a catalog question: Query a part of `provider/id` or the name, Provider one provider, Limit per page
// (0: all), Cursor a Next, Online the harness's current list.
type CatalogQuery struct {
	// Harness: the harness asked, by its id ("" the default); never sent to its export
	Harness  string   `json:"-"`
	Query    string   `json:"query,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Limit    int      `json:"limit,omitempty"`
	Cursor   string   `json:"cursor,omitempty"`
	Online   bool     `json:"online,omitempty"`
	Sealed   []string `json:"sealed,omitempty"`
}

// HarnessCatalog is the harness's answer: its providers, a page of models, Next the following page's cursor.
type HarnessCatalog struct {
	Providers []HarnessProvider `json:"providers"`
	Models    []HarnessModel    `json:"models"`
	Next      *string           `json:"next"`
}

// HarnessProvider: Key.Env the key variables (none: another sign-in), Key.Extra beyond one key; API when known.
type HarnessProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  struct {
		Env    []string `json:"env"`
		Sealed bool     `json:"sealed"`
		Extra  string   `json:"extra,omitempty"`
	} `json:"key"`
	Custom  bool   `json:"custom"`
	API     string `json:"api,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
}

// HarnessModel: a model under its provider; Price nil is unpriced.
type HarnessModel struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Price    *struct {
		Input  json.Number `json:"input"`
		Output json.Number `json:"output"`
	} `json:"price,omitempty"`
	Context        *json.Number `json:"context,omitempty"`
	Output         *json.Number `json:"output,omitempty"`
	Tools          *bool        `json:"tools,omitempty"`
	Variants       []string     `json:"variants,omitempty"`
	DefaultVariant string       `json:"default_variant,omitempty"`
	Aliases        []string     `json:"aliases,omitempty"`
}

// ParseHarnessCatalog reads a catalog answer, its numbers kept as written.
func ParseHarnessCatalog(data []byte) (*HarnessCatalog, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var c HarnessCatalog
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if c.Providers == nil || c.Models == nil {
		return nil, errors.New("not a catalog answer")
	}
	return &c, nil
}

// Catalog is the box's harness's catalog.
type Catalog interface {
	// Ask answers q; false when the harness's catalog cannot answer.
	Ask(q CatalogQuery) (*HarnessCatalog, bool)
}

// askProvider: provider id's entry (nil: unknown) and models from the whole catalog, asked once; ok false: no answer.
func askProvider(cat Catalog, id string, current bool) (*HarnessProvider, []HarnessModel, bool) {
	if cat == nil {
		return nil, nil, false
	}
	got, ok := cat.Ask(CatalogQuery{Online: current})
	if !ok || got == nil {
		return nil, nil, false
	}
	var models []HarnessModel
	for _, m := range got.Models {
		if m.Provider == id {
			models = append(models, m)
		}
	}
	for i := range got.Providers {
		if got.Providers[i].ID == id {
			return &got.Providers[i], models, true
		}
	}
	return nil, models, true
}

// numValue: a number as the catalog's `any` values hold it (nil for none).
func numValue(n *json.Number) any {
	if n == nil {
		return nil
	}
	return *n
}

type ModelCatalog struct {
	V         int               `json:"v"`
	Source    string            `json:"source"`
	BuiltAt   string            `json:"built_at"`
	Providers []CatalogProvider `json:"providers"`
	Models    []CatalogModel    `json:"models"`
	Next      string            `json:"next,omitempty"`
}

type CatalogProvider struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	EnvNames []string `json:"env_names"`
	// OneKey: abox can run the provider with one sealed key (ProviderEnvNames accepts it).
	OneKey      bool `json:"one_key"`
	OpenAIStyle bool `json:"openai_style"`
	Custom      bool `json:"custom,omitempty"`
	KeySealed   bool `json:"key_sealed"`
	// SignIn: the harness runs the provider on its own sign-in (Config.SignIn): no key needed, and sealing one switches
	// the box to per-token billing.
	SignIn   bool     `json:"sign_in,omitempty"`
	Testable bool     `json:"testable"`
	UsedBy   []string `json:"used_by"`
}

// CatalogModel is one model; Also is another reference it is named by (a block's `modelID`), set by the overlay only.
type CatalogModel struct {
	Ref      string       `json:"ref"`
	Provider string       `json:"provider"`
	Name     string       `json:"name"`
	Cost     *CatalogCost `json:"cost"`
	Context  any          `json:"context"`
	Output   any          `json:"output"`
	Tools    *bool        `json:"tools"`
	Variants []string     `json:"variants"`
	// DefaultVariant: the variant the harness uses when the reference names none ("" it does not say).
	DefaultVariant string   `json:"default_variant,omitempty"`
	Aliases        []string `json:"aliases,omitempty"`
	Also           []string `json:"also,omitempty"`
}

type CatalogCost struct {
	Input  any `json:"input"`
	Output any `json:"output"`
}

// BuildCatalog: the picker's catalog from the harness's whole answer.
func BuildCatalog(answer *HarnessCatalog, builtAt string) *ModelCatalog {
	c := &ModelCatalog{V: CatalogVersion, Source: CatalogBundled, BuiltAt: builtAt, Providers: []CatalogProvider{}, Models: []CatalogModel{}}
	if answer.Next != nil {
		c.Next = *answer.Next
	}
	known := map[string]bool{}
	for _, p := range answer.Providers {
		if p.ID == "" || known[p.ID] {
			continue
		}
		known[p.ID] = true
		name := p.Name
		if name == "" {
			name = p.ID
		}
		env := append([]string{}, p.Key.Env...)
		c.Providers = append(c.Providers, CatalogProvider{
			ID: p.ID, Name: name, EnvNames: env, Custom: p.Custom,
			OneKey:      len(env) > 0 && !isReservedEnv(env[0]) && p.Key.Extra == "",
			OpenAIStyle: p.BaseURL != "" && p.API == APIOpenAI,
			UsedBy:      []string{},
		})
	}
	for _, m := range answer.Models {
		if m.Provider == "" || m.ID == "" {
			continue
		}
		c.Models = append(c.Models, catalogModelOf(m))
		if !known[m.Provider] {
			known[m.Provider] = true
			c.Providers = append(c.Providers, CatalogProvider{ID: m.Provider, Name: m.Provider, EnvNames: []string{}, UsedBy: []string{}})
		}
	}
	return c
}

func catalogModelOf(m HarnessModel) CatalogModel {
	var in, out any
	if m.Price != nil {
		in, out = m.Price.Input, m.Price.Output
	}
	model := catalogModel(m.Provider, m.ID, m.Name, in, out, numValue(m.Context), numValue(m.Output))
	model.Tools = m.Tools
	if m.Variants != nil {
		model.Variants = append([]string{}, m.Variants...)
	}
	model.DefaultVariant = m.DefaultVariant
	model.Aliases = append([]string(nil), m.Aliases...)
	return model
}

func catalogModel(provider, id, name string, in, out, context, output any) CatalogModel {
	if name == "" {
		name = id
	}
	m := CatalogModel{Ref: provider + "/" + id, Provider: provider, Name: name, Variants: []string{},
		Context: alt(context, nil), Output: alt(output, nil)}
	if in, out = alt(in, nil), alt(out, nil); in != nil && out != nil {
		m.Cost = &CatalogCost{Input: in, Output: out}
	}
	return m
}

// Overlay lays the box's own providers, model blocks (which replace a provider's models), keys and users over the
// catalog. A block's models join q's first page only, and only those q's words name.
func (c *ModelCatalog) Overlay(cfg *Config, q CatalogQuery, has func(id string) bool, users func(id string) []string) {
	blocks := map[string]Provider{}
	index := map[string]int{}
	for i, p := range c.Providers {
		index[p.ID] = i
	}
	for _, named := range cfg.Providers {
		id, block := named.ID, named.Value
		if !ValidProviderID(id) {
			continue
		}
		blocks[id] = block
		if _, ok := index[id]; !ok && block.Settings.BaseURL != "" {
			index[id] = len(c.Providers)
			c.Providers = append(c.Providers, CatalogProvider{ID: id, Name: id, EnvNames: []string{}, Custom: true, UsedBy: []string{}})
		}
		if len(block.Models) > 0 && (q.Provider == "" || q.Provider == id) {
			c.replaceModels(id, block.Models, q)
		}
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		override := overrideEnv(blocks[p.ID].Env)
		if len(override) > 0 {
			p.OneKey = true
		}
		custom := blocks[p.ID].Settings.BaseURL != ""
		p.Testable = p.OneKey && (custom || p.OpenAIStyle)
		p.KeySealed = ValidProviderID(p.ID) && has(p.ID)
		p.SignIn = cfg.SignIn(p.ID)
		p.UsedBy = users(p.ID)
		if p.UsedBy == nil {
			p.UsedBy = []string{}
		}
	}
}

func (c *ModelCatalog) replaceModels(id string, ms []Named[Model], q CatalogQuery) {
	catalog := map[string]CatalogModel{}
	kept := c.Models[:0]
	for _, m := range c.Models {
		if m.Provider == id {
			catalog[strings.TrimPrefix(m.Ref, id+"/")] = m
			continue
		}
		kept = append(kept, m)
	}
	c.Models = kept
	for _, named := range ms {
		k, entry := named.ID, named.Value
		model := catalogModel(id, k, entry.Name, entry.Cost.Input.value(), entry.Cost.Output.value(),
			entry.Limit.Context.value(), entry.Limit.Output.value())
		modelID := interpolateOr(entry.ModelID)
		if modelID != "" && modelID != k {
			model.Also = []string{id + "/" + modelID}
		}
		from, ok := catalog[k]
		if !ok {
			from, ok = catalog[modelID]
		}
		if ok {
			if entry.Name == "" {
				model.Name = from.Name
			}
			if model.Cost == nil {
				model.Cost = from.Cost
			}
			if model.Context == nil {
				model.Context = from.Context
			}
			if model.Output == nil {
				model.Output = from.Output
			}
			model.Tools, model.Variants = from.Tools, from.Variants
		}
		if q.Cursor != "" || !namedBy(model, q.Query) {
			continue
		}
		c.Models = append(c.Models, model)
	}
}

// namedBy: query (any case) is part of the model's reference, another reference of it or its name.
func namedBy(m CatalogModel, query string) bool {
	q := strings.ToLower(query)
	if q == "" {
		return true
	}
	for _, s := range append([]string{m.Ref, m.Name}, m.Also...) {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

func overrideEnv(list []string) []string {
	var names []string
	for _, n := range list {
		if s := interpolateOr(n); s != "" {
			names = append(names, s)
		}
	}
	return names
}

func (c *ModelCatalog) Only(id string) bool {
	var ps []CatalogProvider
	for _, p := range c.Providers {
		if p.ID == id {
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 {
		return false
	}
	ms := []CatalogModel{}
	for _, m := range c.Models {
		if m.Provider == id {
			ms = append(ms, m)
		}
	}
	c.Providers, c.Models = ps, ms
	return true
}

func (c *ModelCatalog) Format() ([]byte, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func ParseModelCatalog(data []byte) (*ModelCatalog, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var c ModelCatalog
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if c.V != CatalogVersion || c.Providers == nil || c.Models == nil {
		return nil, errors.New("not a catalog of this version")
	}
	return &c, nil
}
