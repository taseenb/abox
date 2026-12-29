package apply

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A box may hold harnesses beside its default: each one the configuration holds is rendered into its own
// folder, with its own deployed admin tree, checked, planned and written as the default's is.

// otherHarnessesOf: the release harnesses cfg holds besides def, by id: each one's installed record, else the release's
// manifest (an add renders it before its install, as harnessOf the default). An outside record of a harness's id is
// never one.
func (b *Box) otherHarnessesOf(cfg *box.Config, cat ext.Catalog, def string) []*ext.Manifest {
	return otherHarnessesAt(b.S.FS, b.P, cfg, cat, def)
}

func otherHarnessesAt(files sys.FS, p box.Paths, cfg *box.Config, cat ext.Catalog, def string) []*ext.Manifest {
	in, _ := box.LoadInstance(files, p.Instance)
	var state ext.State
	if in != nil {
		state, _ = ext.StateOf(in)
	}
	var out []*ext.Manifest
	for _, id := range cat.Harnesses() {
		if id == def || cfg.Extension(id) == nil {
			continue
		}
		if i, ok := state[id]; ok && i.Origin != ext.OriginAbox {
			continue
		}
		if m := ext.ActiveHarnessIn(state, id); m != nil && m.ID == id {
			out = append(out, m)
		} else {
			out = append(out, cat[id])
		}
	}
	return out
}

// otherAdminHarness: the first of the deployed configuration's harnesses besides def that keeps an admin tree; nil none.
func otherAdminHarness(files sys.FS, p box.Paths, cat ext.Catalog, def string) *ext.Manifest {
	for _, m := range otherHarnessesAt(files, p, ReadConfig(files, p.ConfigDeployed), cat, def) {
		if m.HarnessProfile().Admin != nil {
			return m
		}
	}
	return nil
}

// otherRenders renders the configuration's other harnesses (def: its default, nil none) with the admin tree set when
// one keeps the box's (adminFor); a failed one keeps its error.
func (b *Harness) otherRenders(src renderSource, def *ext.Manifest, set *AdminSet) []harnessRendered {
	id := ""
	if def != nil {
		id = def.ID
	}
	var out []harnessRendered
	for _, m := range b.otherHarnessesOf(src.cfg, src.cat, id) {
		tree, dir := b.adminFor(m, set)
		r, err := b.renderHarness(src, m, tree, dir)
		if err != nil {
			r.ID, r.Err = m.ID, err
		}
		if r.ID != "" {
			out = append(out, r)
		}
	}
	return out
}

// adminFor: the admin tree harness m renders with, and its deployed folder: set when m keeps the box's admin tree
// (adminHarness), else m's own deployed one (none when it keeps none).
func (b *Harness) adminFor(m *ext.Manifest, set *AdminSet) (*AdminTree, string) {
	if o := b.adminHarness(); m == nil || (o != nil && o.ID == m.ID) {
		return b.adminTreeOf(set), b.AdminDeployed()
	}
	dir, own := b.adminOf(m)
	return b.adminTreeOf(own), dir
}

// adminOf: harness m's deployed admin tree's folder ("" when it keeps none) and its files.
func (b *Harness) adminOf(m *ext.Manifest) (string, *AdminSet) {
	h := m.HarnessProfile()
	if h == nil || h.Admin == nil {
		return "", &AdminSet{}
	}
	dir := adminDeployedDir(b.P, h.Admin)
	return dir, b.adminSetAt(dir)
}

// adminTreeOf: the request's admin tree of set, nil without one.
func (b *Harness) adminTreeOf(set *AdminSet) *AdminTree {
	if set.Root == "" {
		return nil
	}
	return b.withPlugins(set.Tree())
}

// all: the renders with a harness, the default's first.
func (h harnessRendered) all() []harnessRendered {
	var out []harnessRendered
	if h.ID != "" {
		out = append(out, h)
	}
	return append(out, h.Others...)
}

// said: a line about render r: the default's as it is, another harness's with its id.
func (h harnessRendered) said(r harnessRendered, line string) string {
	if r.ID == h.ID {
		return line
	}
	return fmt.Sprintf("%s: %s", r.ID, line)
}

// HiddenFrom: what harness id's units are denied, from the release's catalog at p: the other harnesses' own paths under
// home (ext.Catalog.HiddenFrom), then their folders under /run (ext.Catalog.HiddenRun).
func HiddenFrom(files sys.FS, p box.Paths, id, home string) []string {
	cat, _ := Catalog(files, p.Tree, p)
	return append(ext.HomePaths(home, cat.HiddenFrom(id)), cat.HiddenRun(p.Root, id)...)
}

// HarnessWall: the lines that deny a unit that belongs to no harness, run as the agents' account (the workspace helper,
// the agents' user manager), every release harness's own files: each harness's own paths under home and its /run/ID
// (HiddenFrom with no id), then an empty /run/credentials (box.CredentialsWall: such a unit loads no credential). A tree
// whose catalog cannot be read renders no harness's unit either; the doctor checks the wall against the box's catalog.
func HarnessWall(files sys.FS, p box.Paths, home string) []string {
	var out []string
	// a tree with no catalog has no harness to hide (and no load to count)
	if _, err := files.Lstat(CatalogDir(p.Tree)); err == nil {
		for _, h := range HiddenFrom(files, p, "", home) {
			out = append(out, "InaccessiblePaths=-"+h)
		}
	}
	return append(out, box.CredentialsWall(p.Root, "")...)
}

// adminDeployedDir: the deployed copy of admin tree a (/etc/abox/<dir>-admin).
func adminDeployedDir(p box.Paths, a *ext.Admin) string { return filepath.Join(p.Etc, a.Dir+"-admin") }

// lists sets the section's every list, so its JSON has [] for nothing, never null.
func (p *PlanHarness) lists() {
	for _, l := range []*[]string{&p.Lines, &p.Diff, &p.Problems} {
		if *l == nil {
			*l = []string{}
		}
	}
}

// harnessPlans: the default harness's section and the other harnesses'.
func (b *Config) harnessPlans(source string) (PlanHarness, []PlanHarness) {
	h, err := b.harnessRender(source, b.planAdmin)
	if err != nil {
		return PlanHarness{ID: h.ID, State: HarnessInvalid, Problems: []string{err.Error()}}, nil
	}
	var others []PlanHarness
	for _, o := range h.Others {
		others = append(others, b.harnessPlan(o))
	}
	return b.harnessPlan(h), others
}

// HarnessDrift: how the harness's config folder differs from its render of the deployed configuration (the plan's
// lines); nil when it does not or the harness has no render. A failed render is an error.
func (b *Harness) HarnessDrift() ([]string, error) {
	h, err := b.harnessRender(b.P.ConfigDeployed, nil)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range h.all() {
		if r.Err != nil {
			return nil, r.Err
		}
		f, err := b.PlanHarnessFiles(HarnessConfigDir(b.P, r.ID), r.R, r.Targets)
		if err != nil {
			return nil, err
		}
		// the config folder's files only: the doctor's other checks cover the plugins' configurations in the agents' home
		for _, l := range append(append(prefixed("add ", f.Added), prefixed("change ", f.Changed)...), prefixed("remove ", f.Removed)...) {
			if !strings.Contains(l, " ~/") {
				out = append(out, h.said(r, l))
			}
		}
	}
	return out, nil
}

func prefixed(p string, l []string) []string {
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, p+x)
	}
	return out
}
