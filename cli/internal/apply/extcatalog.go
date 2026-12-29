package apply

import (
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

func CatalogDir(tree string) string { return filepath.Join(tree, "extensions") }

func UnitTemplate(tree, name string) string { return filepath.Join(tree, "systemd", name) }

// Catalog is the extensions this box can have: the tree's own and those added from outside. It is the one loader: every
// reader calls it or CatalogAt, never ext.Load (TestOneCatalogLoader).
func Catalog(r ext.Reader, tree string, p box.Paths) (ext.Catalog, []string) {
	return CatalogAt(r, CatalogDir(tree), p)
}

// A broken outside entry is left out and is not among the problems: one broken outside extension must not stop the box.
func CatalogAt(r ext.Reader, dir string, p box.Paths) (ext.Catalog, []string) {
	l := load(r, dir, box.OutsideCatalog(p))
	return l.cat, l.problems
}

// Installs: what the installer does with the tree's extensions, from extensions/install.json.
func Installs(r ext.Reader, tree string, cat ext.Catalog) (ext.Installs, []string) {
	return ext.ReadInstalls(r, CatalogDir(tree), cat)
}

func Outside(r ext.Reader, tree string, p box.Paths) []ext.OutsideEntry {
	_, entries := CatalogWithOutside(r, tree, p)
	return entries
}

func CatalogWithOutside(r ext.Reader, tree string, p box.Paths) (ext.Catalog, []ext.OutsideEntry) {
	l := load(r, CatalogDir(tree), box.OutsideCatalog(p))
	return l.cat, l.outside
}

type loaded struct {
	cat      ext.Catalog
	problems []string
	outside  []ext.OutsideEntry
}

func (l loaded) clone() loaded {
	return loaded{maps.Clone(l.cat), slices.Clone(l.problems), slices.Clone(l.outside)}
}

// catalogs caches this process's disk loads by their two folders and key (ext.SettledKey), so a config sync parses each
// manifest once. A load is kept only when every entry is settled; any later write changes an entry's time, so the next
// call reloads (an ext add in the same process sees its tree).
var catalogs = struct {
	sync.Mutex
	m map[[2]string]keyedLoad
}{m: map[[2]string]keyedLoad{}}

type keyedLoad struct {
	key string
	l   loaded
}

var catalogLoads atomic.Int64

func load(r ext.Reader, dir, outside string) loaded {
	at := [2]string{dir, outside}
	key, keep := catalogKey(r, dir, outside)
	if keep {
		catalogs.Lock()
		k, ok := catalogs.m[at]
		catalogs.Unlock()
		if ok && k.key == key {
			return k.l.clone()
		}
	}
	catalogLoads.Add(1)
	var l loaded
	l.cat, l.problems = ext.Load(r, dir, ext.OriginAbox)
	l.outside = l.cat.Admit(ext.ReadOutside(r, outside, l.cat.IDs()))
	if keep {
		catalogs.Lock()
		catalogs.m[at] = keyedLoad{key, l.clone()}
		catalogs.Unlock()
	}
	return l
}

// catalogKey: a load's key and whether it may be kept (from disk, every entry settled, every folder walked or absent).
func catalogKey(r ext.Reader, dir, outside string) (string, bool) {
	if _, disk := r.(sys.OSFS); !disk {
		return "", false
	}
	var b strings.Builder
	for _, folder := range []string{dir, outside} {
		if folder == "" {
			b.WriteString("none\n")
			continue
		}
		if _, err := r.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			b.WriteString("absent\n")
			continue
		}
		key, ok := ext.SettledKey(r, folder)
		if !ok {
			return "", false
		}
		b.WriteString(key + "\n")
	}
	return b.String(), true
}

// NoRepoHost: the one wording for a box with no repo host (ext.NoProvider), the repo hosts of the box's catalog named.
func NoRepoHost(r ext.Reader, p box.Paths, so string) string {
	cat, _ := Catalog(r, p.Tree, p)
	return ext.NoProvider(ext.RepoHostContract, cat.ProvidersOf(ext.RepoHostContract), so)
}

// RepoHostOf is sys.RepoHostOf whose ErrNoRepoHost says NoRepoHost's words (the catalog's repo hosts named, never a
// literal ID); errors.Is still finds sys.ErrNoRepoHost.
func RepoHostOf(f sys.FS, p box.Paths) (*sys.RepoHost, error) {
	h, err := sys.RepoHostOf(f, p.Root)
	if errors.Is(err, sys.ErrNoRepoHost) {
		return nil, sys.NoRepoHostError(NoRepoHost(f, p, ""))
	}
	return h, err
}

// NoHarness: the one wording for a box with no harness (ext.NoHarness), the harnesses of the box's catalog named.
func NoHarness(r ext.Reader, p box.Paths, so string) string {
	cat, _ := Catalog(r, p.Tree, p)
	return ext.NoHarness(cat, so)
}
