package box

import "testing"

// FixtureCatalog is fixtureCatalog for the package's outside tests.
func FixtureCatalog(t *testing.T) Catalog { return &fixtureCatalog{t: t} }
