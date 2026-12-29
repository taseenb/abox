package box

import (
	"slices"
	"strings"
)

// The validation of the model choice (the active harness's option models) and the providers' blocks.

func (v *validation) customModel(c *Object, path, ref string) {
	provider, model, _ := strings.Cut(StripVariant(ref), "/")
	providers, ok := field(c, "providers").(*Object)
	if !ok {
		return
	}
	block, ok := alt(field(providers, provider), nil).(*Object)
	if !ok {
		return
	}
	models, ok := alt(field(block, "models"), NewObject()).(*Object)
	if !ok || len(models.keys) == 0 {
		return
	}
	for _, k := range models.keys {
		if k == model {
			return
		}
		if id, ok := alt(field(models.values[k], "modelID"), "").(string); ok && id == model {
			return
		}
	}
	v.add(path, "model "+model+" is not defined under providers."+provider+".models")
}

func (v *validation) providers(c *Object) {
	if has(c, "providers") && !isObject(field(c, "providers")) {
		v.add("providers", "must be an object")
	}
	providers, ok := entries(alt(field(c, "providers"), NewObject()))
	if !ok {
		return
	}
	for _, pe := range providers {
		v.provider(pe.key, pe.value)
	}
}

// harness is optional; null and absent read the one harness under extensions. A present key names a harness there.
func (v *validation) harness(c *Object) {
	h := field(c, "harness")
	if h == nil {
		return
	}
	id, ok := h.(string)
	switch {
	case !ok || !IsHarness(id):
		v.add("harness", "must be a harness's id ("+strings.Join(HarnessIDs(), " or ")+")")
	case !has(field(c, "extensions"), id):
		v.add("harness", "names "+id+", which extensions does not hold. Run sudo abox ext add "+id)
	}
}

// namedHarness: a repository's or project's harness (at path p) is a harness's id the configuration holds under
// extensions, as the root's; absent (or null) is none: its runs start on the next one named, else the default.
func (v *validation) namedHarness(c, o *Object, p string) {
	h := field(o, "harness")
	if h == nil {
		return
	}
	id, ok := h.(string)
	switch {
	case !ok || !IsHarness(id):
		v.add(p+".harness", "must be a harness's id ("+strings.Join(HarnessIDs(), " or ")+")")
	case !has(field(c, "extensions"), id):
		v.add(p+".harness", "names "+id+", which extensions does not hold. Run sudo abox ext add "+id)
	}
}

// models: each harness's option models the configuration holds (the default's first), checked as the runner does; a
// provider block that lists models bounds them.
func (v *validation) models(c *Object) {
	harness := HarnessIn(c)
	v.harnessModels(c, harness)
	for _, id := range HarnessIDs() {
		if id != harness && has(field(c, "extensions"), id) {
			v.harnessModels(c, id)
		}
	}
}

// harnessModels: harness's option models (extensions.<harness>.models), when the configuration holds them.
func (v *validation) harnessModels(c *Object, harness string) {
	ModelsKey := ModelsKeyOf(harness)
	if !has(field(c, "extensions"), harness) || !has(at(c, "extensions", harness), "models") {
		return
	}
	o, ok := at(c, "extensions", harness, "models").(*Object)
	if !ok {
		v.add(ModelsKey, "must be an object")
		return
	}
	for _, k := range o.keys {
		if !slices.Contains([]string{"default", "small", "abox", "roles"}, k) {
			v.add(ModelsKey+"."+k, "unknown key")
		}
	}
	for _, key := range []string{"default", "small", "abox"} {
		path, value := ModelsKey+"."+key, field(o, key)
		switch {
		case value == nil || value == "":
		case modelRefOK(value):
			v.customModel(c, path, value.(string))
		default:
			v.add(path, modelRefRule(value))
		}
	}
	roles, ok := present(o, "roles", NewObject()).(*Object)
	if !ok {
		v.add(ModelsKey+".roles", "must be an object")
		return
	}
	re, _ := entries(roles)
	for _, role := range re {
		path := ModelsKey + ".roles." + role.key
		switch {
		case !slices.Contains(Roles, role.key):
			v.add(path, "is not a role (expected "+strings.Join(Roles, ", ")+")")
		case !modelRefOK(role.value):
			v.add(path, modelRefRule(role.value))
		default:
			v.customModel(c, path, role.value.(string))
		}
	}
}
