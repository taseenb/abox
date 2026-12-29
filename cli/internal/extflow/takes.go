package extflow

import (
	"fmt"
	"maps"
	"slices"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
)

// takes: what m names that is somebody else's on this box: the folder of a package that m (its record rec, nil when it
// has none) did not install, which abox would give to root and m's hooks would read, and a credential that another
// extension left sealed, whose value m's service would get.
func (v *View) takes(e Env, m *ext.Manifest, rec *ext.Installed) []string {
	var out []string
	for _, dir := range m.PackageFolders() {
		if _, err := e.S.FS.Lstat(v.P.Root + dir); err == nil && (rec == nil || !rec.MadePackageFolder(dir)) {
			out = append(out, fmt.Sprintf("data.dirs: %s exists, and %s did not make it. An outside extension may hold a package's folder only when it installs the package itself", dir, m.ID))
		}
	}
	for _, records := range []ext.State{v.State, v.Kept} {
		for _, id := range slices.Sorted(maps.Keys(records)) {
			for _, name := range slices.Sorted(maps.Keys(m.Credentials)) {
				if id == m.ID || !records[id].Journal.Has(ext.KindCredential, name) {
					continue
				}
				if other := v.Cat[id]; other != nil {
					if _, declared := other.Credentials[name]; declared {
						continue // the catalog's check names it
					}
				}
				out = append(out, fmt.Sprintf("credentials: %q is still sealed for %s. Run %sext purge %s to delete it, or choose another name", name, id, render.BoxHint, id))
			}
		}
	}
	return out
}
