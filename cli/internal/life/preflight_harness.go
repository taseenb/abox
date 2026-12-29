package life

import (
	"cmp"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
)

// harnessPackages: one row for the chosen harness, whatever its packages: in place (the first one's version and folder), or
// to be installed when one of its pinned npm packages is missing; none with no harness.
func (p *Preflight) harnessPackages() {
	if p.Harness == "" {
		return
	}
	cat, _ := apply.Catalog(p.S.FS, p.Src, p.P)
	m := cat[p.Harness]
	if m == nil || m.Packages == nil || len(m.Packages.Npm) == 0 {
		return
	}
	name, there := cmp.Or(m.Name, m.ID), ""
	for _, n := range m.Packages.Npm {
		dir := filepath.Join(p.P.Root, n.Dir())
		version, _ := n.Installed(p.S.FS.ReadFile, dir)
		if version == "" {
			p.line("plan", name, "will install v"+n.Version)
			return
		}
		there = cmp.Or(there, "v"+version+" in "+dir)
	}
	p.line("ok", name, there)
}
