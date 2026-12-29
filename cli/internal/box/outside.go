package box

import "path/filepath"

const OutsideCatalogMode = 0o700

// OutsideCatalog: outside extensions (root 0700), under the state directory an upgrade never touches.
func OutsideCatalog(p Paths) string {
	if p.StateDir == "" {
		return ""
	}
	return filepath.Join(p.StateDir, "extensions")
}
