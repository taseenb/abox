package diag

import (
	"cmp"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
)

// checkOtherHarnessModels: each harness installed besides the default gets the model rows the default gets,
// named with its id: no default model is a warning (it runs nothing, and it is not made the default); each of
// its providers not already said gets its key row; its models are checked on its own catalog for a price and that it
// can run them. said: the providers already said. With one harness, nothing more is said.
func (d *Doctor) checkOtherHarnessModels(cfg *box.Config, keys box.Keys, said []string) {
	defer d.aboutHarness(d.about)()
	for _, m := range d.otherHarnesses() {
		id, name := m.ID, cmp.Or(m.Name, m.ID)
		d.about = id
		hc := cfg.ForHarness(id)
		if hc.Models.Default == "" {
			d.warn(id+" model", name+" has no model, so it runs nothing. Set one with sudo abox model set --harness "+id+
				" default <provider/model>")
		}
		for _, pid := range hc.Referenced() {
			if !slices.Contains(said, pid) {
				said = append(said, pid)
				d.providerRow(hc, keys, pid, nil)
			}
		}
		cat := d.catalogOf(id)
		d.checkModelPrices(hc, cat, id+" ")
		d.checkRoleModels(hc, cat, name, id+" ")
	}
}

// catalogOf: harness id's model catalog: the test's when it gives one, else the box's asked for id (nil: none).
func (d *Doctor) catalogOf(id string) box.Catalog {
	if d.opt.Cat != nil {
		return d.opt.Cat
	}
	if d.ab.Cat == nil {
		return nil
	}
	return d.ab.CatalogOf(id)
}
