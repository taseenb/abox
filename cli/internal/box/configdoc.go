package box

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ConfigDoc is the admin configuration as written: each edit is a named change to the ordered document, so a write
// keeps the admin's key order and numbers. Its root is nil when the document is not a JSON object (every edit fails).
type ConfigDoc struct {
	root *Object
	// harness: the harness whose models the model edits change (OfHarness); "": the default's (HarnessIn)
	harness string
}

// EditConfig wraps a parsed document (ParseDoc) for its edits.
func EditConfig(doc any) *ConfigDoc {
	root, _ := doc.(*Object)
	return &ConfigDoc{root: root}
}

// NewConfigDoc is the installer's skeleton: admin, the default harness (the seed's), no repository, prefix, and the
// seed's providers, limits, extensions.
func NewConfigDoc(admin string, seeded *Object) *ConfigDoc {
	mentions := NewObject()
	mentions.Set("prefix", "/abox")
	limits := NewObject()
	limits.Set("max_fix_loops", json.Number("2"))
	limits.Set("max_cost_per_run_usd", json.Number("2"))
	limits.Set("max_cost_per_day_usd", json.Number("15"))
	cfg := NewObject()
	cfg.Set("schema_version", json.Number(strconv.Itoa(ConfigSchemaVersion)))
	cfg.Set("admin_user", admin)
	cfg.Set("repos", []any{})
	cfg.Set("mentions", mentions)
	if p := field(seeded, "providers"); p != nil {
		cfg.Set("providers", p)
	}
	cfg.Set("limits", limits)
	exts, ok := field(seeded, "extensions").(*Object)
	if !ok {
		exts = NewObject()
	}
	cfg.Set("extensions", exts)
	d := &ConfigDoc{root: cfg}
	d.SettleHarness()
	return d
}

// SeededFor is the installer's seed (SeededConfig's) as an object, the models under harness's option ("": none).
func SeededFor(seed, model, small, harness string) *Object {
	o, _ := SeededConfig(seed, model, small, harness).(*Object)
	return o
}

// IsObject: the document is a JSON object (its edits can apply).
func (d *ConfigDoc) IsObject() bool { return d.root != nil }

// Doc is the edited document, for Format and the callers that hand it on.
func (d *ConfigDoc) Doc() any {
	if d.root == nil {
		return nil
	}
	return d.root
}

func (d *ConfigDoc) Bytes() []byte { return Format(d.Doc()) }

// object is root's key as an object, made in place of a null when create says so; false when it is something else.
func (d *ConfigDoc) object(parent *Object, key string, create bool) (o *Object, ok bool) {
	if parent == nil {
		return nil, false
	}
	switch x := field(parent, key).(type) {
	case *Object:
		return x, true
	case nil:
		if create {
			o = NewObject()
			parent.Set(key, o)
		}
		return o, true
	}
	return nil, false
}

// OfHarness: d's model edits (SetModel, SetSmallModel, SetAboxModel, SetRole, DropRole) acting on harness id's models,
// extensions.<id>.models; "" the default's. A model edit never adds a harness: one the document does not
// hold has no place for a model.
func (d *ConfigDoc) OfHarness(id string) *ConfigDoc { return &ConfigDoc{root: d.root, harness: id} }

// ModelsHarness: the harness whose models the model edits change: OfHarness's when the document holds it, else the
// default ("" none: no place for a model).
func (d *ConfigDoc) ModelsHarness() string {
	if d.root == nil {
		return ""
	}
	if d.harness == "" {
		return HarnessIn(d.root)
	}
	if !has(field(d.root, "extensions"), d.harness) {
		return ""
	}
	return d.harness
}

// harnessModels: the edited harness's option models (ModelsHarness), made when create says so; nil and ok when absent.
// With no harness there is no place for a model: nil, and not ok when create says so.
func (d *ConfigDoc) harnessModels(create bool) (*Object, bool) {
	if d.root == nil {
		return nil, false
	}
	return d.harnessModelsOf(d.ModelsHarness(), create)
}

// harnessModelsOf: harness id's option models (extensions.<id>.models), as harnessModels.
func (d *ConfigDoc) harnessModelsOf(id string, create bool) (*Object, bool) {
	if id == "" {
		return nil, !create
	}
	exts, ok := d.object(d.root, "extensions", create)
	if !ok || exts == nil {
		return nil, ok
	}
	harness, ok := d.object(exts, id, create)
	if !ok || harness == nil {
		return nil, ok
	}
	return d.object(harness, "models", create)
}

// SetModel sets the default model (models.default); "" drops it.
func (d *ConfigDoc) SetModel(ref string) bool { return d.setModels("default", ref) }

// SetHarnessModel sets harness id's default model (extensions.<id>.models.default), its entry made when absent: a
// harness beside the default (ext add ID --model REF).
func (d *ConfigDoc) SetHarnessModel(id, ref string) bool {
	if d.root == nil || !IsHarness(id) || ref == "" {
		return false
	}
	models, ok := d.harnessModelsOf(id, true)
	if !ok || models == nil {
		return false
	}
	models.Set("default", ref)
	return true
}

// SetSmallModel sets the small model (models.small); "" drops it.
func (d *ConfigDoc) SetSmallModel(ref string) bool { return d.setModels("small", ref) }

// SetAboxModel sets the abox agent's model (models.abox); "" drops it.
func (d *ConfigDoc) SetAboxModel(ref string) bool { return d.setModels("abox", ref) }

func (d *ConfigDoc) setModels(key, ref string) bool {
	models, ok := d.harnessModels(ref != "")
	if !ok {
		return false
	}
	switch {
	case models == nil:
	case ref == "":
		models.Delete(key)
	default:
		models.Set(key, ref)
	}
	return true
}

// SetRole sets models.roles.ROLE.
func (d *ConfigDoc) SetRole(role, ref string) bool {
	models, ok := d.harnessModels(true)
	if !ok {
		return false
	}
	roles, ok := d.object(models, "roles", true)
	if !ok {
		return false
	}
	roles.Set(role, ref)
	return true
}

// DropRole drops models.roles.ROLE, and roles when it empties.
func (d *ConfigDoc) DropRole(role string) bool {
	models, ok := d.harnessModels(false)
	if !ok || models == nil {
		return ok
	}
	roles, ok := d.object(models, "roles", false)
	if !ok || roles == nil {
		return ok
	}
	roles.Delete(role)
	if len(roles.Keys()) == 0 {
		models.Delete("roles")
	}
	return true
}

// SetLimit sets limits.KEY to v as given (a number, "auto"); the limits object is made when absent.
func (d *ConfigDoc) SetLimit(key string, v any) bool {
	limits, ok := d.object(d.root, "limits", true)
	if ok {
		limits.Set(key, v)
	}
	return ok
}

// DropLimit drops limits.KEY (its default applies); the limits object is made when absent.
func (d *ConfigDoc) DropLimit(key string) bool {
	limits, ok := d.object(d.root, "limits", true)
	if ok {
		limits.Delete(key)
	}
	return ok
}

// Extensions is the extensions object, made when absent; ok is false when it is something else.
func (d *ConfigDoc) Extensions() (*Object, bool) { return d.object(d.root, "extensions", true) }

// ExtensionEntry is extensions.ID as written, without making anything.
func (d *ConfigDoc) ExtensionEntry(id string) (any, bool) {
	exts, ok := field(d.Doc(), "extensions").(*Object)
	if !ok {
		return nil, false
	}
	return exts.Get(id)
}

// SetExtension sets extensions.ID to opts (the first harness becomes the default, SettleHarness).
func (d *ConfigDoc) SetExtension(id string, opts any) bool {
	exts, ok := d.Extensions()
	if ok {
		d.SettleHarness() // the harness there stays the default when the file names none yet
		exts.Set(id, opts)
		d.SettleHarness()
	}
	return ok
}

// EnsureExtension adds extensions.ID with opts when it is not there; added says it was.
func (d *ConfigDoc) EnsureExtension(id string, opts *Object) (added, ok bool) {
	exts, ok := d.Extensions()
	if !ok {
		return false, false
	}
	if _, there := exts.Get(id); there {
		return false, true
	}
	d.SettleHarness() // the harness there stays the default when the file names none yet
	exts.Set(id, opts)
	d.SettleHarness()
	return true, true
}

// SettleHarness keeps the root harness with extensions after an edit of them: a harness it names that is gone is
// dropped, and with none named the first harness there becomes the default (none there: no key). An edit that adds an
// extension settles before it too, so a file naming no harness keeps the one it holds as its default.
func (d *ConfigDoc) SettleHarness() {
	if d.root == nil {
		return
	}
	exts := field(d.root, "extensions")
	if id, ok := field(d.root, "harness").(string); ok && IsHarness(id) && !has(exts, id) {
		d.root.Delete("harness")
	}
	if field(d.root, "harness") != nil {
		return
	}
	if id := firstHarnessIn(exts); id != "" {
		d.root.Delete("harness") // a null one
		d.root.SetAfter("harness", "admin_user", id)
	}
}

// SetHarness names id the default harness (the root harness, after admin_user); false when the document is no object.
// The caller checks that extensions holds it (validation refuses a root harness naming none there).
func (d *ConfigDoc) SetHarness(id string) bool {
	if d.root == nil {
		return false
	}
	d.root.SetAfter("harness", "admin_user", id)
	return true
}

// DropExtension drops extensions.ID (and the root harness that names it, SettleHarness).
func (d *ConfigDoc) DropExtension(id string) bool {
	exts, ok := d.Extensions()
	if ok {
		exts.Delete(id)
		d.SettleHarness()
	}
	return ok
}

// repos is the repos list; absent, null and false read as empty. ok is false for anything else.
func (d *ConfigDoc) repos() (list []any, ok bool) {
	if d.root == nil {
		return nil, false
	}
	list, ok = alt(field(d.Doc(), "repos"), []any{}).([]any)
	return list, ok
}

// HasRepo: an entry has exactly this slug.
func (d *ConfigDoc) HasRepo(slug string) bool {
	list, _ := field(d.Doc(), "repos").([]any)
	for _, r := range list {
		if s, _ := field(r, "slug").(string); s == slug {
			return true
		}
	}
	return false
}

// AppendRepo appends entry, removing nothing (the validator refuses a case-only repeat).
func (d *ConfigDoc) AppendRepo(entry *Object) bool {
	list, ok := d.repos()
	if !ok {
		return false
	}
	d.root.Set("repos", append(list, entry))
	return true
}

// AddRepo replaces the entry of entry's slug (any case) and puts it last.
func (d *ConfigDoc) AddRepo(entry *Object) bool {
	slug, _ := field(entry, "slug").(string)
	if _, ok := d.DropRepo(slug); !ok {
		return false
	}
	list, _ := field(d.Doc(), "repos").([]any)
	d.root.Set("repos", append(list, entry))
	return true
}

// DropRepo drops the entries of slug (any case).
func (d *ConfigDoc) DropRepo(slug string) (found, ok bool) {
	list, ok := d.repos()
	if !ok {
		return false, false
	}
	kept := []any{}
	for _, r := range list {
		if s, isStr := field(r, "slug").(string); isStr && strings.EqualFold(s, slug) {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	d.root.Set("repos", kept)
	return found, true
}

// RepoCount is jq's `.repos | length` (the installer's "no repository yet"): ok is false where jq fails.
func (d *ConfigDoc) RepoCount() (int, bool) {
	switch v := field(d.Doc(), "repos").(type) {
	case nil:
		return 0, true
	case bool:
		return 0, !v
	case []any:
		return len(v), true
	case *Object:
		return len(v.Keys()), true
	case string:
		return utf8.RuneCountInString(v), true
	case json.Number:
		f, err := v.Float64()
		return int(math.Abs(f)), err == nil
	}
	return 0, false
}

type RepoFields struct {
	Base        *string
	Setup, Test *[]string
	Enabled     *bool
	TimeoutMin  *int
	// MaxParallelRuns: 0 removes the repository's own limit.
	MaxParallelRuns *int
	// Harness: the harness its runs start on, by its id; "" removes it (its project's, else the default).
	Harness *string
	// agentd's keys: ToggleDefault, "" and 0 remove the key (agentd's default).
	NewThreadHint, PlanFirst, KeepPlan *Toggle
	PlanFolder                         *string
	HandoffTokens                      *int
}

// Toggle: a boolean key's change: on, off, or removed (ToggleDefault: agentd's default).
type Toggle uint8

const (
	ToggleDefault Toggle = iota
	ToggleOn
	ToggleOff
)

func (f RepoFields) Empty() bool {
	return f.Base == nil && f.Setup == nil && f.Test == nil && f.Enabled == nil && f.TimeoutMin == nil &&
		f.MaxParallelRuns == nil && f.Harness == nil && f.NewThreadHint == nil && f.PlanFirst == nil &&
		f.KeepPlan == nil && f.PlanFolder == nil && f.HandoffTokens == nil
}

// SetRepoFields changes the entry of slug in place, keeping its place and every key not told to change.
func (d *ConfigDoc) SetRepoFields(slug string, f RepoFields) (found, ok bool) {
	list, ok := d.repos()
	if !ok {
		return false, false
	}
	for _, item := range list {
		entry, isEntry := item.(*Object)
		if s, isStr := field(entry, "slug").(string); !isEntry || !isStr || !strings.EqualFold(s, slug) {
			continue
		}
		setRepoFields(entry, f)
		return true, true
	}
	return false, true
}

func setRepoFields(entry *Object, f RepoFields) {
	if f.Base != nil {
		entry.Set("base", *f.Base)
	}
	commands := func(key string, list *[]string) {
		if list == nil {
			return
		}
		out := make([]any, 0, len(*list))
		for _, c := range *list {
			out = append(out, c)
		}
		entry.Set(key, out)
	}
	commands("setup", f.Setup)
	commands("test", f.Test)
	if f.Enabled != nil {
		entry.Set("enabled", *f.Enabled)
	}
	if f.TimeoutMin != nil {
		entry.Set("timeout_min", *f.TimeoutMin)
	}
	setOrDelete(entry, "max_parallel_runs", f.MaxParallelRuns, 0)
	setHarness(entry, f.Harness)
	for _, t := range []struct {
		key string
		to  *Toggle
	}{{"new_thread_hint", f.NewThreadHint}, {"plan_first", f.PlanFirst}, {"keep_plan", f.KeepPlan}} {
		switch {
		case t.to == nil:
		case *t.to == ToggleDefault:
			entry.Delete(t.key)
		default:
			entry.Set(t.key, *t.to == ToggleOn)
		}
	}
	setOrDelete(entry, "plan_folder", f.PlanFolder, "")
	setOrDelete(entry, "handoff_tokens", f.HandoffTokens, 0)
}

// setOrDelete: key set to *v, or removed when *v is none; nil leaves it.
func setOrDelete[T comparable](entry *Object, key string, v *T, none T) {
	switch {
	case v == nil:
	case *v == none:
		entry.Delete(key)
	default:
		entry.Set(key, *v)
	}
}

// setHarness: a repository's or project's harness set (an id) or removed ("").
func setHarness(entry *Object, id *string) {
	switch {
	case id == nil:
	case *id == "":
		entry.Delete("harness")
	default:
		entry.Set("harness", *id)
	}
}
