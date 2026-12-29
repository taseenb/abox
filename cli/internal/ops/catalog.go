package ops

import (
	"context"

	"github.com/taseenb/abox/cli/internal/box"
)

// CatalogArgs: catalog.models' question, passed to the harness (Harness, by its id; none: the default); Limit 0: all.
type CatalogArgs struct {
	Harness  string `json:"harness,omitempty"`
	Query    string `json:"query,omitempty"`
	Provider string `json:"provider,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
}

func catalogModels(ctx context.Context, d Deps, a CatalogArgs) (*box.ModelCatalog, error) {
	if a.Limit < 0 || len(a.Query) > 200 || len(a.Cursor) > 64 || (a.Provider != "" && !box.ValidProviderID(a.Provider)) {
		return nil, BadRequest("catalog.models needs a valid query, provider, limit and cursor")
	}
	if err := forHarness(ctx, d, a.Harness); err != nil {
		return nil, err
	}
	w, err := credsWorld(ctx, d)
	if err != nil {
		return nil, err
	}
	c, err := w.Catalog(box.CatalogQuery{Harness: a.Harness, Query: a.Query, Provider: a.Provider, Limit: a.Limit, Cursor: a.Cursor})
	return c, credsError(err, "")
}
