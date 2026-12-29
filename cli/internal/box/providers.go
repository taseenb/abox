package box

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Which providers the configuration refers to, and which sealed credential and variable holds each key. abox names no
// provider: variable names, endpoint and models come from the harness's catalog unless a `providers.<id>` block says
// otherwise.

// ValidProviderID: no `_` (the sealed file name maps `_` to `-`, so `a_b` and `a-b` would collide).
func ValidProviderID(id string) bool { return providerID.MatchString(id) }

var providerCredential = regexp.MustCompile(`^provider_[a-z0-9][a-z0-9.-]*$`)

func ValidProviderCredential(name string) bool {
	return providerCredential.MatchString(name)
}

func at(v any, keys ...string) any {
	for _, k := range keys {
		v = field(v, k)
	}
	return v
}

func FieldOf(v any, key string) any { return field(v, key) }

func str(v any) string {
	s, _ := v.(string)
	return s
}

func providerOf(ref string) string {
	id, _, _ := strings.Cut(ref, "/")
	return id
}

func appendOnce(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// refs: the default model's, the small model's, the abox agent's, then each role's reference, in file order ("" when not
// set).
func (o HarnessModels) refs() []string {
	out := []string{o.Default, o.Small, o.Abox}
	for _, r := range o.Roles {
		out = append(out, r.Value)
	}
	return out
}

// provider: the providers block of id, if there is one.
func (c *Config) provider(id string) (Provider, bool) {
	for _, p := range c.Providers {
		if p.ID == id {
			return p.Value, true
		}
	}
	return Provider{}, false
}

// Referenced: the providers the models name (the default, the small one, the abox agent's, the roles'), each once, in
// that order.
func (c *Config) Referenced() []string {
	out := []string{}
	for _, s := range c.Models.refs() {
		if s != "" {
			out = appendOnce(out, providerOf(s))
		}
	}
	return out
}

func (c *Config) DefaultProviderID() string { return providerOf(c.Models.Default) }

func (c *Config) ProviderUsers(id string) string {
	var users []string
	if providerOf(c.Models.Default) == id {
		users = append(users, "default model")
	}
	if providerOf(c.Models.Small) == id {
		users = append(users, "small model")
	}
	if providerOf(c.Models.Abox) == id {
		users = append(users, "abox model")
	}
	for _, r := range c.Models.Roles {
		if providerOf(r.Value) == id {
			users = append(users, "role "+r.ID)
		}
	}
	return strings.Join(users, ", ")
}

// blockModelID: the modelID of provider id's block model m, else m.
func (c *Config) blockModelID(id, m string) string {
	p, _ := c.provider(id)
	for _, model := range p.Models {
		if model.ID == m && model.Value.ModelID != "" {
			return model.Value.ModelID
		}
	}
	return m
}

// ProviderModelIDs: a `#variant` is not part of the model: p/m#max and p/m#high are one model to probe.
func (c *Config) ProviderModelIDs(id string) []string {
	out := []string{}
	for _, s := range c.Models.refs() {
		if s == "" {
			continue
		}
		p, m, found := strings.Cut(StripVariant(s), "/")
		if !found || p != id || m == "" || strings.ContainsAny(s, "\n") {
			continue
		}
		out = appendOnce(out, c.blockModelID(id, m))
	}
	return out
}

type ConfiguredModel struct {
	Kind, Ref string
}

func (c *Config) ModelsConfigured() []ConfiguredModel {
	var out []ConfiguredModel
	if s := c.Models.Default; s != "" {
		out = append(out, ConfiguredModel{"default", s})
	}
	if s := c.Models.Small; s != "" {
		out = append(out, ConfiguredModel{"small", s})
	}
	if s := c.Models.Abox; s != "" {
		out = append(out, ConfiguredModel{"abox", s})
	}
	for _, r := range c.Models.Roles {
		if r.Value != "" {
			out = append(out, ConfiguredModel{"role " + r.ID, r.Value})
		}
	}
	return out
}

type Keys struct {
	Has func(name string) bool
}

func (k Keys) CredName(id string) string { return "provider_" + id }

func (k Keys) HasKey(id string) bool { return k.Has(k.CredName(id)) }

func (k Keys) CredProvider(cred string) string {
	if id, ok := strings.CutPrefix(cred, "provider_"); ok {
		return id
	}
	return ""
}

// CatalogKnows: the harness's catalog answers and knows provider id.
func CatalogKnows(cat Catalog, id string) bool {
	p, _, ok := askProvider(cat, id, false)
	return ok && p != nil
}

func ProviderEnvNames(c *Config, cat Catalog, id string) ([]string, error) {
	if p, _ := c.provider(id); strings.Join(p.Env, "\n") != "" {
		return slices.Clone(p.Env), nil
	}
	entry, _, ok := askProvider(cat, id, false)
	if !ok {
		return nil, fmt.Errorf("the harness's catalog is not available. Check that the harness is installed and try again, or set providers.%s.env", id)
	}
	if entry == nil {
		return nil, fmt.Errorf("provider %s is not in the harness's catalog and has no env setting. Set providers.%s.env", id, id)
	}
	names := entry.Key.Env
	if len(names) == 0 {
		return nil, fmt.Errorf("provider %s has no API-key environment variable in the catalog, because it signs in another way. Set providers.%s.env to give it one", id, id)
	}
	if providerEnvReserved(id, names[0]) {
		return nil, fmt.Errorf("provider %s reads %s, a name that abox reserves. It cannot be used with one sealed key", id, names[0])
	}
	if entry.Key.Extra != "" {
		return nil, fmt.Errorf("provider %s needs more than an API key (%s). It works with one key only when providers.%s.env is set", id, entry.Key.Extra, id)
	}
	return names[:1], nil
}

// Endpoint: the admin's `providers.<id>.settings.baseURL` (a custom provider), else the catalog's endpoint and API.
func Endpoint(c *Config, cat Catalog, id string) (string, string) {
	if url := c.baseURL(id); url != "" {
		return url, ""
	}
	entry, _, ok := askProvider(cat, id, false)
	if !ok || entry == nil {
		return "", ""
	}
	return entry.BaseURL, entry.API
}

func interpolate(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return strings.TrimSuffix(string(FormatCompact(v)), "\n")
}

// baseURL: provider id's block's settings.baseURL ("" when none).
func (c *Config) baseURL(id string) string {
	p, _ := c.provider(id)
	return p.Settings.BaseURL
}

// ProbeStyleOpenAI: the key probe (`GET <base>/models`, Bearer) applies: a custom or OpenAI-compatible provider.
func ProbeStyleOpenAI(c *Config, cat Catalog, id string) bool {
	if c.baseURL(id) != "" {
		return true
	}
	url, api := Endpoint(c, cat, id)
	return url != "" && api == APIOpenAI
}

// ProviderEnvFile: the non-secret `NAME credential` lines (root's, 0444), ABOX_PROVIDER_ENV in the default harness's
// unit, which agentd reads too.
func ProviderEnvFile(p Paths) string { return filepath.Join(p.Etc, "provider-env") }

// HarnessProviderEnvFile: another harness's own provider-env (/etc/abox/provider-env.ID), its models' providers'
// lines.
func HarnessProviderEnvFile(p Paths, id string) string {
	return filepath.Join(p.Etc, "provider-env."+id)
}

// EnvBody is the provider-env file's lines and the warnings about providers left out.
func EnvBody(c *Config, cat Catalog, keys Keys) ([]string, []string) {
	var lines, warnings []string
	owner := map[string]string{}
	for _, id := range c.Referenced() {
		if !ValidProviderID(id) {
			warnings = append(warnings, fmt.Sprintf("provider id '%s' is not valid, so abox skipped it", id))
			continue
		}
		if !keys.HasKey(id) {
			continue
		}
		cred := keys.CredName(id)
		names, err := ProviderEnvNames(c, cat, id)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		for _, name := range names {
			if name == "" {
				continue
			}
			// one variable holds one key: a second provider on the same name would silently replace the first's
			if o, taken := owner[name]; taken && o != cred {
				warnings = append(warnings, fmt.Sprintf("provider %s reads %s, which the key of %s already uses, so %s's key is not exported. Give one of them its own variable with providers.<id>.env", id, name, o, id))
				continue
			}
			owner[name] = cred
			lines = append(lines, name+" "+cred)
		}
	}
	return lines, warnings
}

type CredentialPair struct {
	Name, File string
}

func CredentialPairs(c *Config, keys Keys, credstore string) []CredentialPair {
	var out []CredentialPair
	for _, id := range c.Referenced() {
		if !ValidProviderID(id) || !keys.HasKey(id) {
			continue
		}
		cred := keys.CredName(id)
		out = append(out, CredentialPair{cred, credstore + "/" + CredentialFile(cred)})
	}
	return out
}

// CredentialPairsOfAll: CredentialPairs over every harness c holds (HeldHarnesses, each on its own models), each
// credential once: agentd's lines and the cycle's, which redact a run's keys by value whatever its harness. A harness's
// own unit takes its own models' pairs only (CredentialPairs of ForHarness).
func CredentialPairsOfAll(c *Config, keys Keys, credstore string) []CredentialPair {
	var out []CredentialPair
	for _, h := range append(c.HeldHarnesses(), "") {
		hc := c
		if h != "" {
			hc = c.ForHarness(h)
		}
		for _, p := range CredentialPairs(hc, keys, credstore) {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// HeldHarnesses: the harnesses c holds: its default (the root harness) first, then each other release harness under
// its extensions, in the release's order.
func (c *Config) HeldHarnesses() []string {
	out := []string{}
	if c == nil {
		return out
	}
	if c.Harness != "" {
		out = append(out, c.Harness)
	}
	for _, h := range HarnessIDs() {
		if h != c.Harness && c.Extension(h) != nil {
			out = append(out, h)
		}
	}
	return out
}

func CredentialLines(pairs []CredentialPair) string {
	var lines []string
	for _, p := range pairs {
		lines = append(lines, "LoadCredentialEncrypted="+p.Name+":"+p.File)
	}
	return strings.Join(lines, "\n")
}

// ---- an extension's model (models.NAME): the admin's own choice, else the harness's models in turn ----

// APIOpenAI: an OpenAI-compatible endpoint, the one API whose base URL and reasoning an extension's model is given;
// every other API is a word the harness's catalog and the extension's manifest share.
const APIOpenAI = "openai"

// ModelFallbacks: the harness's models an extension's model falls back on, in turn.
var ModelFallbacks = []string{"small", "default"}

// ModelOption is the admin's own choice of an extension's model, its object option's values ("" when not given).
type ModelOption struct {
	Provider, Model, BaseURL, Reasoning string
}

// ModelSpec is how an extension's model is selected.
type ModelSpec struct {
	// Who is the extension, as the reasons name it (Memory).
	Who string
	// Option is where the admin's own choice is set (extensions.hindsight.llm).
	Option string
	// Explicit is that choice; nil: none is given.
	Explicit *ModelOption
	// APIs: the APIs the extension speaks (its manifest's apis); none: any.
	APIs []string
}

// fallback: the reference of one of ModelFallbacks.
func (o HarnessModels) fallback(key string) string {
	if key == "small" {
		return o.Small
	}
	return o.Default
}

// fallbackKind: what a reason calls one of the harness's model keys.
func fallbackKind(key string) string {
	if key == "small" {
		return "small model"
	}
	return "default model"
}

// ModelChoice is a model selected for an extension, or why none is (OK false, Reason).
type ModelChoice struct {
	OK        bool
	Reason    string
	Class     string
	ModelID   string
	BaseURL   string
	Source    string
	Provider  string
	Ref       string
	Reasoning string
	selected  bool // Source, Provider, Ref and Reasoning are set (a selection, not a candidate)
}

func (m ModelChoice) JSON() []byte {
	o := NewObject()
	o.Set("ok", m.OK)
	if !m.OK {
		o.Set("reason", m.Reason)
		return FormatCompact(o)
	}
	o.Set("class", m.Class)
	o.Set("model_id", m.ModelID)
	o.Set("base_url", m.BaseURL)
	if m.selected {
		o.Set("source", m.Source)
		o.Set("provider", m.Provider)
		o.Set("ref", m.Ref)
		o.Set("reasoning", m.Reasoning)
	}
	return FormatCompact(o)
}

// Credential is the sealed credential of the model's provider's key, provider_<id>; none for an invalid id.
func (m ModelChoice) Credential(keys Keys) string {
	if !ValidProviderID(m.Provider) {
		return ""
	}
	return keys.CredName(m.Provider)
}

func modelFail(reason string) ModelChoice { return ModelChoice{Reason: reason} }

// candidate: a custom provider or the catalog's API, each only when the extension speaks that API.
func (s ModelSpec) candidate(c *Config, cat Catalog, id, model, baseOverride string) ModelChoice {
	modelID := model
	block, _ := c.provider(id)
	for _, m := range block.Models {
		if m.ID == model || m.Value.ModelID == model {
			if m.Value.ModelID != "" {
				modelID = m.Value.ModelID
			}
			break
		}
	}
	or := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	unsupported := modelFail(fmt.Sprintf("%s cannot use provider %s (its API is not one %s supports)", s.Who, id, s.Who))
	speaks := func(class string) bool { return len(s.APIs) == 0 || slices.Contains(s.APIs, class) }
	if url := c.baseURL(id); url != "" {
		if !speaks(APIOpenAI) {
			return unsupported
		}
		return ModelChoice{OK: true, Class: APIOpenAI, ModelID: modelID, BaseURL: or(baseOverride, url)}
	}
	unavailable := modelFail(fmt.Sprintf("the harness's catalog is not available, so provider %s cannot be checked", id))
	entry, _, ok := askProvider(cat, id, false)
	if !ok {
		return unavailable
	}
	if entry == nil {
		return modelFail(fmt.Sprintf("provider %s is not in the harness's catalog and has no providers block", id))
	}
	class, url := entry.API, entry.BaseURL
	if class == "" || !speaks(class) {
		return unsupported
	}
	if class == APIOpenAI {
		url = or(baseOverride, url)
		if url == "" {
			return modelFail(fmt.Sprintf("provider %s has no base URL %s could use", id, s.Who))
		}
	} else {
		url = ""
	}
	return ModelChoice{OK: true, Class: class, ModelID: modelID, BaseURL: url}
}

// with marks a usable candidate with its source and reasoning (`none` unless the admin's own choice says otherwise).
func (m ModelChoice) with(source, provider, ref, reasoning string) ModelChoice {
	if !m.OK {
		return m
	}
	m.selected = true
	m.Source, m.Provider, m.Ref = source, provider, ref
	m.Reasoning = ""
	if m.Class == APIOpenAI {
		m.Reasoning = reasoning
		if reasoning == "" {
			m.Reasoning = "none"
		}
	}
	return m
}

// SelectModel is the model an extension runs on: the admin's own choice, else the first ModelFallbacks model whose
// provider speaks one of the extension's APIs. A `#variant` is the harness's: the extension gets the base model. With
// an own choice, Provider is set even when it does not resolve.
func SelectModel(c *Config, cat Catalog, spec ModelSpec) ModelChoice {
	if e := spec.Explicit; e != nil {
		choice := spec.candidate(c, cat, e.Provider, e.Model, e.BaseURL).with(spec.Option, e.Provider, e.Provider+"/"+e.Model, e.Reasoning)
		choice.Provider = e.Provider
		return choice
	}
	var reasons []string
	for _, key := range ModelFallbacks {
		kind := fallbackKind(key)
		ref := StripVariant(c.Models.fallback(key))
		if ref == "" {
			continue
		}
		id, model := providerOf(ref), ref
		if _, after, found := strings.Cut(ref, "/"); found {
			model = after
		}
		cand := spec.candidate(c, cat, id, model, "")
		if cand.OK {
			return cand.with(kind, id, ref, "")
		}
		reasons = append(reasons, "the "+kind+": "+cand.Reason)
	}
	if len(reasons) == 0 {
		ways := []string{spec.Option}
		for _, key := range ModelFallbacks {
			ways = append(ways, "a "+fallbackKind(key))
		}
		return modelFail(fmt.Sprintf("no model is configured for %s (set %s)", spec.Who, orWords(ways)))
	}
	return modelFail(strings.Join(reasons, "; ") + "; set " + spec.Option + " to give " + spec.Who + " a model of its own")
}

// orWords: "a", "a or b", "a, b or c".
func orWords(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

func interpolateOr(v any) string {
	if v == nil || v == false {
		return ""
	}
	return interpolate(v)
}

// SignIn: provider id is the harness's subscription.provider, whose models run on its sealed key or, with none, on the
// harness's own sign-in. An extension's model on the provider still needs the key.
func (c *Config) SignIn(id string) bool {
	return id != "" && c != nil && c.Harness != "" && Harnesses().SubscriptionOf(c.Harness) == id
}
