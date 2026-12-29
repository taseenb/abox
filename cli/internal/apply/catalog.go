package apply

import (
	"errors"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The model catalog is the box's harness's `catalog` export; the core renders it.

// ModelCatalog is the harness's answer to q, as the picker shows it.
func (b *Box) ModelCatalog(q box.CatalogQuery) (*box.ModelCatalog, error) {
	got, ok := b.Cat.Ask(q)
	if !ok {
		return nil, errors.New("the harness's catalog did not answer. Is the harness installed? Try again")
	}
	return box.BuildCatalog(got, b.probeTime()), nil
}

// catalogHarness: harness asked's id ("" the box's harness), its deployed admin configuration file ("" none) and its
// env_prefixes; "" for a harness the box has none of.
func (b *Box) catalogHarness(asked string) (string, string, []string) {
	id := harnessOfID(b.S.FS, b.P, b.configuredHarness()) // none: no model catalog
	if asked != "" && asked != id {
		return b.otherCatalogHarness(asked)
	}
	if id == "" {
		return "", "", nil
	}
	in, _ := box.LoadInstance(b.S.FS, b.P.Instance)
	m := ext.ActiveHarness(in, id)
	if m == nil {
		if cat, _ := Catalog(b.S.FS, b.Src, b.P); ext.IsHarness(cat[id]) {
			m = cat[id]
		}
	}
	if m == nil {
		return id, "", nil
	}
	return b.catalogOfManifest(m)
}

// otherCatalogHarness: catalogHarness for a harness besides the default: one the deployed configuration holds (its
// installed record, else the release's manifest), else a release harness by its manifest (an install's added harness,
// asked its model before any configuration is deployed).
func (b *Box) otherCatalogHarness(id string) (string, string, []string) {
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	for _, m := range b.otherHarnessesOf(ReadConfig(b.S.FS, b.P.ConfigDeployed), cat, harnessOfID(b.S.FS, b.P, b.configuredHarness())) {
		if m.ID == id {
			return b.catalogOfManifest(m)
		}
	}
	if ext.IsHarness(cat[id]) {
		return b.catalogOfManifest(cat[id])
	}
	return "", "", nil
}

func (b *Box) catalogOfManifest(m *ext.Manifest) (string, string, []string) {
	prof := m.HarnessProfile()
	config := ""
	if a := prof.Admin; a != nil && a.File("config") != "" {
		if data, err := b.S.FS.ReadFileLimit(filepath.Join(b.P.Etc, a.Dir+"-admin", a.File("config")), 1<<20); err == nil {
			config = string(data)
		}
	}
	return m.ID, config, prof.EnvPrefixes
}

// catalogOf: the model catalog of harness id ("" the default), as box.EnvBody and the model checks ask it.
func (b *Box) catalogOf(id string) box.Catalog { return harnessCatalog{b.Cat, id} }

// CatalogOf: catalogOf for the model verbs of a harness beside the default; "" the box's own (b.Cat).
func (b *Box) CatalogOf(id string) box.Catalog {
	if id == "" {
		return b.Cat
	}
	return b.catalogOf(id)
}

type harnessCatalog struct {
	box.Catalog
	id string
}

func (c harnessCatalog) Ask(q box.CatalogQuery) (*box.HarnessCatalog, bool) {
	q.Harness = c.id
	return c.Catalog.Ask(q)
}
