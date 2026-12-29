package ext

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// An extension's models: the admin's own choice (an object option) or else one of the harness's models on the APIs it
// speaks. A service listing one loads its provider's key and gets its placeholders; hooks get the models, never a key.
// An install whose model does not resolve or whose provider key is not sealed is refused.

// apiPattern: the catalog's word for an API.
var apiPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Model is one of an extension's models.
type Model struct {
	// Option: the object option holding the admin's choice.
	Option string `json:"option" schema:"required"`
	// APIs: the APIs the extension speaks (box.APIOpenAI).
	APIs []string `json:"apis" schema:"required"`
}

var (
	// {{models.NAME.FIELD}}'s NAME (letters and _ only)
	modelNamePattern = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)
	// provider and model required, base_url and reasoning optional
	modelOptionKeys = []string{"provider", "model", "base_url", "reasoning"}
)

// ModelFields: what {{models.NAME.FIELD}} and ABOX_EXT_MODELS give: API, provider id, model id, base URL, reasoning,
// and the credential holding the provider's key.
var ModelFields = []string{"api", "provider", "model", "base_url", "reasoning", "credential"}

func (m *Manifest) checkModels(p *problems) {
	for _, name := range sortedKeys(m.Models) {
		md, at := m.Models[name], "models."+name
		if !modelNamePattern.MatchString(name) {
			p.add("models: %q is not a model's name (lowercase letters and _, a letter first, 32 at most)", name)
		}
		m.checkModelOption(p, at, md.Option)
		if len(md.APIs) == 0 {
			p.add("%s.apis is empty. Name the APIs the extension speaks (%s, or a provider's native API)", at, box.APIOpenAI)
		}
		for i, api := range md.APIs {
			switch {
			case !apiPattern.MatchString(api):
				p.add("%s.apis: %q is not an API's name (lowercase letters, digits and -, a letter first)", at, api)
			case slices.Index(md.APIs, api) != i:
				p.add("%s.apis: %s is given twice", at, api)
			}
		}
	}
}

func (m *Manifest) checkModelOption(p *problems, at, name string) {
	o, ok := m.Options[name]
	switch {
	case name == "":
		p.add("%s.option is empty. Name the object option that holds the admin's own choice (provider, model)", at)
		return
	case !ok:
		p.add("%s.option %q is not one of the extension's options", at, name)
		return
	case o.Type != "object":
		p.add("%s.option %q is not an object option (provider, model, base_url, reasoning)", at, name)
		return
	}
	for _, k := range sortedKeys(o.Properties) {
		switch prop := o.Properties[k]; {
		case !slices.Contains(modelOptionKeys, k):
			p.add("%s.option: options.%s.%s is not a model's (%s)", at, name, k, strings.Join(modelOptionKeys, ", "))
		case prop.Type != "string":
			p.add("%s.option: options.%s.%s must be a string", at, name, k)
		case k == "provider" && prop.Format != "provider-id":
			p.add("%s.option: options.%s.provider must have format provider-id (it names the provider's key)", at, name)
		}
	}
	for _, k := range []string{"provider", "model"} {
		if _, ok := o.Properties[k]; !ok || !slices.Contains(o.Required, k) {
			p.add("%s.option: options.%s must have %s, required", at, name, k)
		}
	}
}

// ModelSpec: how m's model name is selected, its own choice from options.
func (m *Manifest) ModelSpec(name string, options map[string]any) box.ModelSpec {
	md := m.Models[name]
	spec := box.ModelSpec{Who: m.Name, Option: "extensions." + m.ID + "." + md.Option, APIs: md.APIs}
	if own, ok := options[md.Option].(map[string]any); ok && len(own) > 0 {
		text := func(key string) string {
			s, _ := Lookup(own, key)
			return s
		}
		spec.Explicit = &box.ModelOption{Provider: text("provider"), Model: text("model"), BaseURL: text("base_url"), Reasoning: text("reasoning")}
	}
	return spec
}

// ModelUse is a model resolved on the box's configuration.
type ModelUse struct {
	ID, Name, Model string
	// Option: where the admin's choice is set (extensions.ID.OPTION).
	Option string
	Choice box.ModelChoice
	// Credential: provider_<id>, holding the provider's key.
	Credential string
}

// SelectModels: m's models by name, resolved on cfg and the resolved options.
func (m *Manifest) SelectModels(cfg *box.Config, options map[string]any, cat box.Catalog, keys box.Keys) []ModelUse {
	var out []ModelUse
	for _, name := range sortedKeys(m.Models) {
		spec := m.ModelSpec(name, options)
		c := box.SelectModel(cfg, cat, spec)
		out = append(out, ModelUse{ID: m.ID, Name: m.Name, Model: name, Option: spec.Option, Choice: c, Credential: c.Credential(keys)})
	}
	return out
}

// Refusal: why the model cannot run ("" when it can): unresolved, or its key not sealed.
func (u ModelUse) Refusal(sealed func(name string) bool) string {
	if !u.Choice.OK {
		return u.Name + " has no model it can use: " + u.Choice.Reason
	}
	if !sealed(u.Credential) {
		id := u.Choice.Provider
		return fmt.Sprintf("%s runs on provider %s, which has no key. Run sudo abox provider login %s, or give %s another model", u.Name, id, id, u.Option)
	}
	return ""
}

// ResolvedModel fills {{models.NAME.FIELD}} and ABOX_EXT_MODELS: never a secret.
type ResolvedModel struct {
	API        string `json:"api"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	BaseURL    string `json:"base_url"`
	Reasoning  string `json:"reasoning"`
	Credential string `json:"credential"`
}

// Resolved: the zero value when unresolved.
func (u ModelUse) Resolved() ResolvedModel {
	if !u.Choice.OK {
		return ResolvedModel{}
	}
	return ResolvedModel{API: u.Choice.Class, Provider: u.Choice.Provider, Model: u.Choice.ModelID, BaseURL: u.Choice.BaseURL, Reasoning: u.Choice.Reasoning,
		Credential: u.Credential}
}

func (r ResolvedModel) Field(field string) (string, bool) {
	switch field {
	case "api":
		return r.API, true
	case "provider":
		return r.Provider, true
	case "model":
		return r.Model, true
	case "base_url":
		return r.BaseURL, true
	case "reasoning":
		return r.Reasoning, true
	case "credential":
		return r.Credential, true
	}
	return "", false
}

// ModelsEnv: ABOX_EXT_MODELS for m, a JSON object by name; "" without models.
func ModelsEnv(m *Manifest, models map[string]ResolvedModel) string {
	if len(m.Models) == 0 {
		return ""
	}
	if models == nil {
		models = map[string]ResolvedModel{}
	}
	data, err := json.Marshal(models)
	if err != nil {
		return ""
	}
	return string(data)
}

// ModelServices: services listing model name, sorted.
func (m *Manifest) ModelServices(name string) []string {
	var out []string
	for _, s := range m.ServiceNames() {
		if slices.Contains(m.Services[s].Models, name) {
			out = append(out, s)
		}
	}
	return out
}

func (m *Manifest) modelReaders(name string) string {
	switch services := m.ModelServices(name); len(services) {
	case 0:
		return "none of its services reads (its hooks are told the model, never the key)"
	case 1:
		return "its service " + services[0] + " reads"
	default:
		return "its services " + strings.Join(services, ", ") + " read"
	}
}

// ServiceModels: the models m's services list, once each, sorted.
func (m *Manifest) ServiceModels() []string {
	var out []string
	for _, s := range m.Services {
		for _, name := range s.Models {
			out = Add(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// ConfiguredOptions: m's resolved options from cfg; a problem leaves the option out (the configuration's check says
// it).
func ConfiguredOptions(m *Manifest, cfg *box.Config) map[string]any {
	var given any
	if raw := cfg.Extension(m.ID); raw != nil {
		given, _ = plain(raw)
	}
	if _, ok := given.(map[string]any); !ok {
		given = nil
	}
	resolved, _ := Resolve(m.Options, given, "extensions."+m.ID)
	return resolved
}
