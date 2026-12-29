package diag

import (
	"cmp"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func unquotedEnv(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if v, ok := strings.CutPrefix(l, `Environment="`); ok && strings.HasSuffix(v, `"`) && !strings.ContainsAny(v[:len(v)-1], `"\\`) {
			l = "Environment=" + v[:len(v)-1]
		}
		out[i] = l
	}
	return out
}

// checkHarnessFiles: a box with no harness installed and none configured is healthy, not extended yet: a warning that
// names the catalog's harnesses to add. A configured harness whose unit is missing is a failure. A harness with a
// server and a config folder has its pins, smoke and drift checked.
func (d *Doctor) checkHarnessFiles() {
	cfg := apply.ReadConfig(d.s.FS, d.p.ConfigDeployed)
	if cfg.Harness != "" && !apply.HarnessServesPort(d.s.FS, d.p) {
		d.checkHarness(cfg)
		return
	}
	if d.phase2() && !isRegular(d.s.FS, filepath.Join(d.p.Systemd, d.harnessUnit())) {
		if cfg.Harness != "" {
			d.fail("harness", "the "+cfg.Harness+" unit is missing. Run sudo abox config sync to write it")
			return
		}
		cat, _ := apply.Catalog(d.s.FS, d.p.Tree, d.p)
		d.warn("harness", ext.NoHarness(cat, ", so no work starts"))
		return
	}
	m := apply.ActiveHarnessManifest(d.s.FS, d.p)
	if m == nil || !d.checkPackages(m) {
		return
	}
	name := cmp.Or(m.Name, m.ID)
	dir := apply.HarnessConfigDir(d.p, m.ID)
	if a := m.HarnessProfile().Admin; a != nil {
		for _, kind := range slices.Sorted(maps.Keys(a.Kinds)) {
			if f := a.File(kind); f != "" && !isRegular(d.s.FS, filepath.Join(dir, f)) {
				d.fail(name+" config", "missing "+filepath.Join(dir, f))
				return
			}
		}
	}
	if problems, err := d.ab.SmokeFolder(m.ID); err != nil || len(problems) > 0 {
		d.fail(name+" config", dir+" fails its checks. Run sudo abox config sync")
	} else {
		d.ok(name+" config", dir+" (its checks pass)")
	}
	if drift, err := d.ab.HarnessDrift(); err != nil || len(drift) > 0 {
		d.warn(name+" drift", "the managed config differs from the deployed config. Run sudo abox config sync")
	}
	d.checkAdminTree()
}

func (d *Doctor) harnessLabel() string {
	if m := apply.ActiveHarnessManifest(d.s.FS, d.p); m != nil && m.Name != "" {
		return m.Name
	}
	return apply.HarnessAt(d.s.FS, d.p)
}

// checkPackages: each pinned npm package is its pin, by the engine's marker (never the binary's own word).
func (d *Doctor) checkPackages(m *ext.Manifest) bool {
	if m.Packages == nil {
		return true
	}
	name := cmp.Or(m.Name, m.ID)
	read := func(path string) ([]byte, error) { return d.s.FS.ReadFileLimit(path, readLimit) }
	for _, n := range m.Packages.Npm {
		dir := filepath.Join(d.p.Root, n.Dir())
		switch version, pinned := n.Installed(read, dir); {
		case pinned:
			d.ok(name, version+" pinned in "+dir)
		case version == "":
			d.fail(name, dir+" holds no pinned "+n.Version+". Run sudo abox config sync")
			return false
		case version == n.Version:
			d.fail(name, dir+" holds "+version+" of another build, not the pinned one. Run sudo abox config sync")
			return false
		default:
			d.fail(name, dir+" holds "+version+", not the pinned "+n.Version+". Run sudo abox config sync")
			return false
		}
	}
	return true
}

// checkHarness: a harness without a server port; its own checks are its extension's.
func (d *Doctor) checkHarness(cfg *box.Config) {
	unit := d.harnessUnit()
	if d.phase2() && !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
		d.fail("harness", "the "+cfg.Harness+" unit is missing. Run sudo abox config sync to write it")
		return
	}
	d.ok("harness", cfg.Harness+" ("+unit+")")
	if m := apply.ActiveHarnessManifest(d.s.FS, d.p); m != nil {
		d.checkPackages(m)
	}
	if rel := box.Harnesses().SkillsLinkOf(cfg.Harness); rel != "" {
		d.checkSkillsLink(cfg.Harness, rel)
	}
	cat, _ := apply.Catalog(d.s.FS, d.p.Tree, d.p)
	for _, l := range HarnessBlockLines(cfg, cat) {
		d.warn(l.Name, l.Text)
	}
	d.checkAdminTree()
}

// HarnessBlockLine: one installed extension's warning, labelled by its manifest's name.
type HarnessBlockLine struct{ Name, Text string }

// HarnessBlockLines: an installed extension with harness blocks is wired only to the harnesses it has a block for;
// for each harness the configuration holds (its default first, then the others by id) without one it is said, a line
// each, by id order (no extension is asked for by its id).
func HarnessBlockLines(cfg *box.Config, cat ext.Catalog) []HarnessBlockLine {
	if cfg.Harness == "" {
		return nil
	}
	harnesses := []string{cfg.Harness}
	for _, h := range cat.Harnesses() {
		if h != cfg.Harness && cfg.Extension(h) != nil {
			harnesses = append(harnesses, h)
		}
	}
	var out []HarnessBlockLine
	for _, h := range harnesses {
		for _, id := range slices.Sorted(maps.Keys(cat)) {
			m := cat[id]
			if m == nil || len(m.Harness) == 0 || m.Harness[h] != nil || cfg.Extension(id) == nil {
				continue
			}
			out = append(out, HarnessBlockLine{m.Name, m.Name + " is not wired for " + h +
				", so the agents run without it. The " + m.Name + " extension has no block for that harness"})
		}
	}
	return out
}

// checkSkillsStore: the units bind the store optionally, so a missing one is said here.
func (d *Doctor) checkSkillsStore() {
	if apply.ReadConfig(d.s.FS, d.p.ConfigDeployed).Harness == "" {
		return
	}
	if store := box.SkillsStore(d.p); !isDir(d.s.FS, store) {
		d.fail("skills store", store+" is missing, so the agents run without the box's skills. Run sudo abox config sync")
	} else {
		d.ok("skills store", store)
	}
}

// checkSkillsLink: the harness's skills_link is root's link to the skills store, checked here because the
// extension's own command check runs in a sandbox that never sees it.
func (d *Doctor) checkSkillsLink(harness, rel string) {
	a := d.ab.Agents()
	store := filepath.Join(a.Home, ".agents", "skills")
	link := filepath.Join(a.Home, filepath.FromSlash(rel))
	relStore, _ := filepath.Rel(filepath.Dir(link), store)
	repair := ". Run sudo abox doctor --fix to repair it"
	info, err := d.s.FS.Lstat(link)
	switch {
	case err != nil:
		d.fail("skills link", link+" is missing, so "+harness+" does not see the box's skills"+repair)
		return
	case info.Mode()&fs.ModeSymlink == 0:
		d.fail("skills link", link+" is not a link to "+store+repair)
		return
	}
	if uid, _, ok := sys.FileOwner(info); ok && d.ab.Owners && uid != 0 {
		d.fail("skills link", link+" is not owned by root, so the agents could repoint it"+repair)
		return
	}
	if target, err := d.s.FS.Readlink(link); err != nil || (target != store && target != relStore) {
		d.fail("skills link", link+" points to "+target+", not "+store+repair)
		return
	}
	d.ok("skills link", link+" -> "+store)
}
