//go:build aboxtesthooks

package apply

// CatalogLoads: how many catalogs this process loaded from their folders (a load kept by catalogs is not one).
func CatalogLoads() int { return int(catalogLoads.Load()) }
