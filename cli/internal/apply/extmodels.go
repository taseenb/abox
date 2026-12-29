package apply

import (
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// ModelUse is an installed extension's resolved model.
type ModelUse = ext.ModelUse

// InstalledModels resolves on cfg the models of every recorded extension (installed or failed), from the record's
// manifest, else the release's. Credentials ask it which keys an extension uses, the doctor whether they resolve. models
// is the harness's catalog (nil: the box's).
func (b *Box) InstalledModels(cfg *box.Config, models box.Catalog) []ext.ModelUse {
	if models == nil {
		models = b.Cat
	}
	var out []ext.ModelUse
	for _, m := range b.installedWithModels() {
		out = append(out, m.SelectModels(cfg, ext.ConfiguredOptions(m, cfg), models, b.Keys())...)
	}
	return out
}

// ConfiguredModels resolves on cfg the models of cfg's extensions from the release catalog, so the installer can ask for
// their providers' keys first. models is the harness's catalog (nil: the box's).
func (b *Box) ConfiguredModels(cfg *box.Config, models box.Catalog) []ext.ModelUse {
	if models == nil {
		models = b.Cat
	}
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	desired, _ := ext.DesiredOf(cat, cfg)
	var out []ext.ModelUse
	for _, id := range cat.IDs() {
		if options, asked := desired[id]; asked && len(cat[id].Models) > 0 {
			out = append(out, cat[id].SelectModels(cfg, options, models, b.Keys())...)
		}
	}
	return out
}

// installedWithModels: recorded extensions with models, in id order (record's manifest, else the release's).
func (b *Box) installedWithModels() []*ext.Manifest {
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	var release ext.Catalog // read only for a record that keeps no manifest
	var out []*ext.Manifest
	for _, id := range state.IDs() {
		m := ext.RecordedOr(state[id], nil)
		if m == nil {
			if release == nil {
				if release, _ = CatalogWithOutside(b.S.FS, b.Src, b.P); release == nil {
					release = ext.Catalog{}
				}
			}
			m = release[id]
		}
		if m != nil && len(m.Models) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// ModelCost is an installed extension with a model and its cost notice (abox does not count its spending).
type ModelCost struct{ Name, Notice string }

// ModelCosts lists the installed extensions with a model, in id order.
func (b *Box) ModelCosts() []ModelCost {
	var out []ModelCost
	for _, m := range b.installedWithModels() {
		out = append(out, ModelCost{Name: m.Name, Notice: box.ModelCostNotice(m.Name)})
	}
	return out
}

// ModelProviders lists, once each, the providers cfg's models name, then those the extensions' models need keys for
// (even when unresolved).
func ModelProviders(cfg *box.Config, uses []ext.ModelUse) []string {
	out := cfg.Referenced()
	for _, u := range uses {
		if id := u.Choice.Provider; id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ModelUsers lists, by name, the extensions whose models run on provider id.
func ModelUsers(uses []ext.ModelUse, id string) []string {
	var out []string
	for _, u := range uses {
		if u.Choice.Provider == id && id != "" && !slices.Contains(out, u.Name) {
			out = append(out, u.Name)
		}
	}
	return out
}
