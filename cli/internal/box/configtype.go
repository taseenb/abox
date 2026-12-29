package box

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// Config is the admin's configuration as one typed value (ConfigFrom). Validate stays the oracle of what a document
// may hold; a key of the wrong type reads as absent here. The config tags are the key table Validate's unknown-key
// check walks (keysAt); an []Named[T] is an object of any keys, in file order.
type Config struct {
	SchemaVersion Number            `config:"schema_version"`
	AdminUser     string            `config:"admin_user"`
	Repos         []Repo            `config:"repos"`
	Projects      []Project         `config:"projects"`
	People        []Person          `config:"people"`
	Bindings      []Binding         `config:"bindings"`
	Mentions      Mentions          `config:"mentions"`
	Providers     []Named[Provider] `config:"providers"`
	Limits        Limits            `config:"limits"`
	Extensions    []Named[any]      `config:"extensions"`
	Backup        Backup            `config:"backup"`
	// harness: the root key as written (Harness is what it means)
	harness string `config:"harness"`
	// ExtensionsInvalid: extensions is there and not an object of options (null is absent).
	ExtensionsInvalid bool `config:"-"`
	// Harness: the box's default harness (HarnessIn: the root harness, else the one under extensions); Models: its
	// model choice, extensions.<Harness>.models.
	Harness string        `config:"-"`
	Models  HarnessModels `config:"-"`
}

// HarnessIn: the document's default harness: its root harness when that names a release harness under extensions,
// else the first of the release's harnesses there; "" when it names none (no harness is a state of the core).
func HarnessIn(root any) string {
	exts := field(root, "extensions")
	if id, ok := field(root, "harness").(string); ok && id != "" && IsHarness(id) && has(exts, id) {
		return id
	}
	return firstHarnessIn(exts)
}

// firstHarnessIn: the first of the release's harnesses in exts, "" none.
func firstHarnessIn(exts any) string {
	for _, id := range HarnessIDs() {
		if has(exts, id) {
			return id
		}
	}
	return ""
}

// ForHarness: c as harness id reads it, its models extensions.<id>.models in place of the default's; c itself when id is
// its harness or none.
func (c *Config) ForHarness(id string) *Config {
	if c == nil || id == "" || id == c.Harness {
		return c
	}
	out := *c
	out.Harness, out.Models = id, modelsFrom(field(c.Extension(id), "models"))
	return &out
}

// ModelsKeyOf: the configuration's path of harness id's model choice.
func ModelsKeyOf(id string) string { return "extensions." + id + ".models" }

// ModelsKey: the path of this configuration's harness's model choice, "" with no harness (no place for a model).
func (c *Config) ModelsKey() string {
	if c == nil || c.Harness == "" {
		return ""
	}
	return ModelsKeyOf(c.Harness)
}

type Repo struct {
	Slug            string   `config:"slug"`
	Base            string   `config:"base"`
	Setup           []string `config:"setup"`
	Test            []string `config:"test"`
	timeoutMin      Number   `config:"timeout_min"`
	enabled         *bool    `config:"enabled"`
	MaxParallelRuns Number   `config:"max_parallel_runs"`
	Harness         string   `config:"harness"`         // its runs' harness when the task names none ("": the project's, else the default)
	newThreadHint   *bool    `config:"new_thread_hint"` // false: a new issue with no command gets no hint (agentd's)
	HandoffTokens   Number   `config:"handoff_tokens"`  // the lead's context at which it hands off (agentd's)
	// agentd's: a bare command plans first; the plan's folder; false drops the plan at delivery
	planFirst  *bool  `config:"plan_first"`
	planFolder string `config:"plan_folder"`
	keepPlan   *bool  `config:"keep_plan"`
}

type Mentions struct {
	prefix *string `config:"prefix"`
}

type Backup struct {
	scheduled *bool `config:"scheduled"`
}

// HarnessModels: a harness's option models: default, small, abox (the abox agent's: `abox ask`) and each role's
// (roles.ROLE) model reference.
type HarnessModels struct {
	Default string
	Small   string
	Abox    string
	Roles   RoleModels
}

// AskModel: the abox agent's model (`abox ask`): the abox slot's, else the default model's ("" when neither is set).
func (m HarnessModels) AskModel() string {
	if m.Abox != "" {
		return m.Abox
	}
	return m.Default
}

// RoleModels: models.roles, each role's model reference in file order; its keys are Roles.
type RoleModels []Named[string]

type Provider struct {
	Settings ProviderSettings `config:"settings"`
	Models   []Named[Model]   `config:"models"`
	Env      []string         `config:"env"`
}

type ProviderSettings struct {
	BaseURL string `config:"baseURL"`
}

type Model struct {
	ModelID string     `config:"modelID"`
	Name    string     `config:"name"`
	Limit   ModelLimit `config:"limit"`
	Cost    ModelCost  `config:"cost"`
}

type ModelLimit struct {
	Context Number `config:"context"`
	Input   Number `config:"input"`
	Output  Number `config:"output"`
}

type ModelCost struct {
	Input  Number     `config:"input"`
	Output Number     `config:"output"`
	Cache  ModelCache `config:"cache"`
}

type ModelCache struct {
	Read  Number `config:"read"`
	Write Number `config:"write"`
}

// Named is one key of an object of any keys and its value, in file order.
type Named[T any] struct {
	ID    string
	Value T
}

// Number is a number as written (`2.0` stays `2.0`); "" is absent.
type Number string

// Float: the number's value; false when absent or not finite.
func (n Number) Float() (float64, bool) {
	if n == "" {
		return 0, false
	}
	return number(json.Number(n))
}

// Int: the number's value when it is whole.
func (n Number) Int() (int, bool) {
	f, ok := n.Float()
	if !ok || !whole(f) {
		return 0, false
	}
	return int(f), true
}

// value: the number as the document's values are (json.Number), nil when absent.
func (n Number) value() any {
	if n == "" {
		return nil
	}
	return json.Number(n)
}

// Extension: extensions.<id>'s options as written, nil when the extension is not configured.
func (c *Config) Extension(id string) any {
	for _, e := range c.Extensions {
		if e.ID == id {
			return e.Value
		}
	}
	return nil
}

// ExtensionOption: extensions.<id>.<name> as written when it is a string, "" otherwise.
func (c *Config) ExtensionOption(id, name string) string {
	v, _ := field(c.Extension(id), name).(string)
	return v
}

// BackupScheduled: backup.scheduled, true when absent.
func (c *Config) BackupScheduled() bool {
	return c.Backup.scheduled == nil || *c.Backup.scheduled
}

// Prefix: mentions.prefix, /abox when absent.
func (m Mentions) Prefix() string {
	if m.prefix == nil {
		return "/abox"
	}
	return *m.prefix
}

// Enabled: the repository's enabled, true when absent.
func (r Repo) Enabled() bool { return r.enabled == nil || *r.enabled }

// TimeoutMin: the repository's own time limit in minutes as written, "" when it has none.
func (r Repo) TimeoutMin() Number { return r.timeoutMin }

// NewThreadHint, PlanFirst, KeepPlan: the repository's own agentd keys as written, nil when absent (agentd's default).
func (r Repo) NewThreadHint() *bool { return r.newThreadHint }
func (r Repo) PlanFirst() *bool     { return r.planFirst }
func (r Repo) KeepPlan() *bool      { return r.keepPlan }

// PlanFolder: the repository's own plan_folder as written, "" when it has none.
func (r Repo) PlanFolder() string { return r.planFolder }

// RepoSlugs: every repository's slug, in order (an entry without one is left out).
func (c *Config) RepoSlugs() []string {
	var slugs []string
	for _, r := range c.Repos {
		if r.Slug != "" {
			slugs = append(slugs, r.Slug)
		}
	}
	return slugs
}

// EnabledRepoSlugs: the slugs of the repositories not turned off.
func (c *Config) EnabledRepoSlugs() []string {
	var slugs []string
	for _, r := range c.Repos {
		if r.Slug != "" && r.Enabled() {
			slugs = append(slugs, r.Slug)
		}
	}
	return slugs
}

// ConfigFrom reads the configuration's document into a Config; a non-object reads as an empty one.
func ConfigFrom(doc any) *Config {
	c := &Config{}
	root, ok := doc.(*Object)
	if !ok {
		return c
	}
	c.SchemaVersion = numberOf(field(root, "schema_version"))
	c.AdminUser = str(field(root, "admin_user"))
	list, _ := field(root, "repos").([]any)
	for _, item := range list {
		if r, ok := item.(*Object); ok {
			c.Repos = append(c.Repos, repoFrom(r))
		}
	}
	c.Projects = projectsFrom(field(root, "projects"), c.Repos)
	c.People = peopleFrom(field(root, "people"))
	c.Bindings = bindingsFrom(field(root, "bindings"))
	c.Mentions.prefix = stringPtr(at(root, "mentions", "prefix"))
	c.Backup.scheduled = boolPtr(at(root, "backup", "scheduled"))
	c.harness = str(field(root, "harness"))
	c.Providers = providersFrom(field(root, "providers"))
	c.Limits = limitsFrom(field(root, "limits"))
	switch exts := field(root, "extensions").(type) {
	case nil:
	case *Object:
		c.Extensions = namedOf(exts, func(v any) (any, bool) { return v, true })
	default:
		c.ExtensionsInvalid = true
	}
	c.Harness = HarnessIn(root)
	if c.Harness != "" { // no harness: no place for a model
		c.Models = modelsFrom(at(root, "extensions", c.Harness, "models"))
	}
	return c
}

func repoFrom(r *Object) Repo {
	return Repo{Slug: str(field(r, "slug")), Base: str(field(r, "base")), Setup: stringsOf(field(r, "setup")),
		Test: stringsOf(field(r, "test")), timeoutMin: numberOf(field(r, "timeout_min")), enabled: boolPtr(field(r, "enabled")),
		MaxParallelRuns: numberOf(field(r, "max_parallel_runs")), Harness: str(field(r, "harness")),
		newThreadHint: boolPtr(field(r, "new_thread_hint")), HandoffTokens: numberOf(field(r, "handoff_tokens")),
		planFirst: boolPtr(field(r, "plan_first")), planFolder: str(field(r, "plan_folder")), keepPlan: boolPtr(field(r, "keep_plan"))}
}

func providersFrom(v any) []Named[Provider] {
	providers, ok := v.(*Object)
	if !ok {
		return nil
	}
	return namedOf(providers, func(p any) (Provider, bool) {
		if _, ok := p.(*Object); !ok {
			return Provider{}, false
		}
		out := Provider{Settings: ProviderSettings{BaseURL: str(at(p, "settings", "baseURL"))}, Env: stringsOf(field(p, "env"))}
		if models, ok := field(p, "models").(*Object); ok {
			out.Models = namedOf(models, modelFrom)
		}
		return out, true
	})
}

func modelsFrom(v any) HarnessModels {
	m := HarnessModels{Default: str(field(v, "default")), Small: str(field(v, "small")), Abox: str(field(v, "abox"))}
	if roles, ok := field(v, "roles").(*Object); ok {
		m.Roles = namedOf(roles, func(r any) (string, bool) { s, ok := r.(string); return s, ok })
	}
	return m
}

func modelFrom(m any) (Model, bool) {
	if _, ok := m.(*Object); !ok {
		return Model{}, false
	}
	n := func(keys ...string) Number { return numberOf(at(m, keys...)) }
	return Model{ModelID: str(field(m, "modelID")), Name: str(field(m, "name")),
		Limit: ModelLimit{Context: n("limit", "context"), Input: n("limit", "input"), Output: n("limit", "output")},
		Cost: ModelCost{Input: n("cost", "input"), Output: n("cost", "output"),
			Cache: ModelCache{Read: n("cost", "cache", "read"), Write: n("cost", "cache", "write")}}}, true
}

func namedOf[T any](o *Object, read func(any) (T, bool)) []Named[T] {
	var out []Named[T]
	for _, k := range o.keys {
		if v, ok := read(o.values[k]); ok {
			out = append(out, Named[T]{ID: k, Value: v})
		}
	}
	return out
}

func numberOf(v any) Number {
	switch n := v.(type) {
	case json.Number:
		return Number(n.String())
	case int:
		return Number(strconv.Itoa(n))
	case int64:
		return Number(strconv.FormatInt(n, 10))
	}
	return ""
}

func stringPtr(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func boolPtr(v any) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

// stringsOf: a list of strings; a list with anything else in it reads as absent.
func stringsOf(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

var (
	configType = reflect.TypeOf(Config{})
	rolesType  = reflect.TypeOf(RoleModels(nil))
)

// keysAt: the keys an object at path may hold (Config's tags); nil when any key may or it is no object of Config.
func keysAt(path []any) []string {
	t := configType
	for _, p := range path {
		switch {
		case t.Kind() == reflect.Slice && isNamed(t.Elem()):
			t = t.Elem().Field(1).Type
		case t.Kind() == reflect.Slice:
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			name, ok := p.(string)
			if !ok {
				return nil
			}
			f, ok := fieldOfTag(t, name)
			if !ok {
				return nil
			}
			t = f.Type
		default:
			return nil
		}
	}
	if t == rolesType {
		return append([]string(nil), Roles...)
	}
	if t.Kind() != reflect.Struct || isNamed(t) {
		return nil
	}
	var keys []string
	for i := range t.NumField() {
		if tag := configTag(t.Field(i)); tag != "" {
			keys = append(keys, tag)
		}
	}
	return keys
}

func isNamed(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.PkgPath() == configType.PkgPath() && strings.HasPrefix(t.Name(), "Named[")
}

func configTag(f reflect.StructField) string {
	if tag := f.Tag.Get("config"); tag != "-" {
		return tag
	}
	return ""
}

func fieldOfTag(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := range t.NumField() {
		if f := t.Field(i); configTag(f) == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
