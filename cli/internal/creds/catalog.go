package creds

import "github.com/taseenb/abox/cli/internal/box"

// Catalog answers `model list` and the picker: the harness searches and pages, the box adds key state.
func (w *World) Catalog(q box.CatalogQuery) (*box.ModelCatalog, error) {
	keys := w.keys()
	q.Sealed = nil
	for _, cred := range w.store.Sealed() {
		if id := keys.CredProvider(cred); box.ValidProviderID(id) {
			q.Sealed = append(q.Sealed, id)
		}
	}
	c, err := w.ab.ModelCatalog(q)
	if err != nil {
		return nil, err
	}
	cfg := w.config()
	uses := w.extModels(cfg)
	c.Overlay(cfg, q, w.keys().HasKey, func(id string) []string { return w.users(cfg, id, uses) })
	return c, nil
}
