package ext

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Isolation between harnesses: both run as the agents' account, so each harness's units, and the person's sessions of
// it, are denied every other harness's own paths in the home. The set is the release's every harness, not the installed
// ones: a unit's text then never changes when a harness is added or removed (no restart of the default's unit under its
// runs), and a path that does not exist is skipped ("-").

// HarnessHome: the home paths (~/REL) harness id keeps to itself in cat: its reserved_home, its data folders in the
// home, and the folders of the plugins cat's extensions give it (Memory's among them); sorted, a path inside another
// left out.
func (c Catalog) HarnessHome(id string) []string {
	m := c[id]
	if !IsHarness(m) {
		return nil
	}
	paths := slices.Clone(m.HarnessProfile().ReservedHome)
	if m.Data != nil {
		paths = append(paths, m.Data.Dirs...)
	}
	for _, eid := range c.IDs() {
		if Trusted(c[eid]) {
			for _, p := range c[eid].HarnessPlugins(id) {
				paths = append(paths, p.Dir)
			}
		}
	}
	return outermost(slices.DeleteFunc(paths, func(p string) bool { return !strings.HasPrefix(p, "~/") }))
}

// HiddenFrom: the home paths (~/REL) harness id's units are denied: every other harness's HarnessHome, but for a path
// that holds or is inside one of id's own.
func (c Catalog) HiddenFrom(id string) []string {
	own := c.HarnessHome(id)
	var out []string
	for _, h := range c.Harnesses() {
		if h == id {
			continue
		}
		for _, p := range c.HarnessHome(h) {
			if !slices.ContainsFunc(own, func(o string) bool { return homeWithin(o, p) || homeWithin(p, o) }) {
				out = append(out, p)
			}
		}
	}
	return outermost(out)
}

// HiddenFolders: the home paths (~/REL) of every release harness's HarnessHome that name a folder, sorted. "-" skips a
// path missing when a unit starts, so these are made before any harness's unit starts (a harness started before
// another's folder exists could read it until it restarts). A name with an extension (~/.x.json) is a file: left to
// its harness.
func (c Catalog) HiddenFolders() []string {
	var out []string
	for _, h := range c.Harnesses() {
		for _, p := range c.HarnessHome(h) {
			if !strings.Contains(strings.TrimPrefix(path.Base(p), "."), ".") {
				out = append(out, p)
			}
		}
	}
	return outermost(out)
}

// HiddenRun: the folders under root's /run that harness id's units, and the person's sessions of it, are denied: every
// other release harness's runtime folder (/run/ID); sorted. The same account owns them, so only the unit's namespace
// keeps them out. The credentials' folders (/run/credentials/UNIT) are walled by box.CredentialsWall instead: a harness's
// unit starts on use and ends when idle, so another's folder comes and goes while it runs, and InaccessiblePaths=-
// hides only a path present at the unit's start.
func (c Catalog) HiddenRun(root, id string) []string {
	var out []string
	for _, h := range c.Harnesses() {
		if h != id {
			out = append(out, root+"/run/"+h)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// HomePaths: paths (~/REL) under home, absolute.
func HomePaths(home string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(p, "~/"))))
	}
	return out
}

// outermost: paths sorted, once each, a path inside another left out.
func outermost(paths []string) []string {
	slices.Sort(paths)
	paths = slices.Compact(paths)
	var out []string
	for _, p := range paths {
		if !slices.ContainsFunc(out, func(o string) bool { return homeWithin(p, o) }) {
			out = append(out, p)
		}
	}
	return out
}

// homeWithin: p is dir or inside it.
func homeWithin(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
