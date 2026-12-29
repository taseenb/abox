package ext

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type OutsideEntry struct {
	ID       string
	Source   *Source
	Manifest *Manifest
	Problems []string
}

// ReadOutside reads every outside catalog entry (but dot folders), checked with every rule and against its approved
// digest.
func ReadOutside(r Reader, dir string, own []string) []OutsideEntry {
	if dir == "" {
		return nil
	}
	folders, err := r.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []OutsideEntry
	for _, f := range folders {
		if !f.IsDir() || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		out = append(out, readOutsideEntry(r, filepath.Join(dir, f.Name()), f.Name(), own))
	}
	return out
}

func readOutsideEntry(r Reader, folder, name string, own []string) OutsideEntry {
	e := OutsideEntry{ID: name}
	p := problems{prefix: name}
	if s, err := readSource(r, filepath.Join(folder, SourceFile)); err != nil {
		p.add("%s: %v", SourceFile, err)
	} else {
		e.Source = s
	}
	tree := filepath.Join(folder, OutsideTree)
	files, err := readOutsideTree(r, tree)
	if err != nil {
		p.add("%v", err)
		e.Problems = p.list
		return e
	}
	m, lines := LoadOutside(FilesReader(tree, files), tree, own)
	p.list = append(p.list, lines...)
	if m != nil {
		m.Source = e.Source
		e.Manifest = m
		if m.ID != name {
			p.add("id %q differs from its folder %q", m.ID, name)
		}
	}
	if digest := DigestFiles(files); e.Source != nil && digest != e.Source.Digest {
		p.add("its tree changed since it was approved (%s, approved %s). Run sudo abox ext update %s --from SOURCE to replace it with an approved tree, or sudo abox ext remove %s to delete it",
			digest, e.Source.Digest, name, name)
	}
	e.Problems = p.list
	return e
}

func readSource(r Reader, file string) (*Source, error) {
	if info, err := r.Lstat(file); err != nil {
		return nil, errors.New("missing")
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := r.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return ParseSource(data)
}

// outsideTrees caches each outside tree's files for the process, keyed by SettledKey: an apply loads the catalog
// several times.
var outsideTrees = struct {
	sync.Mutex
	m map[string]cachedTree
}{m: map[string]cachedTree{}}

type cachedTree struct {
	key   string
	files map[string][]byte
}

func readOutsideTree(r Reader, tree string) (map[string][]byte, error) {
	key, keyed := SettledKey(r, tree)
	if keyed {
		outsideTrees.Lock()
		c, ok := outsideTrees.m[tree]
		outsideTrees.Unlock()
		if ok && c.key == key {
			return c.files, nil
		}
	}
	entries, err := r.ReadTree(tree, digestLimits)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", tree, err)
	}
	files := map[string][]byte{}
	for _, e := range entries {
		switch {
		case e.Mode.IsDir():
		case e.Mode.IsRegular() && e.Link == "":
			files[e.Name] = e.Data
		default:
			return nil, fmt.Errorf("%s: %s is not a regular file", tree, e.Name)
		}
	}
	if keyed {
		outsideTrees.Lock()
		outsideTrees.m[tree] = cachedTree{key, files}
		outsideTrees.Unlock()
	}
	return files, nil
}

// Settled: how old every entry must be for a read to be cached: a write in the same clock tick (a few ms) would keep
// its key.
const Settled = 2 * time.Second

// SettledKey: tree's TreeKey and whether it may key a cache; any later write changes an entry's time, so no write path
// invalidates by hand.
func SettledKey(r Reader, tree string) (key string, keyed bool) {
	key, newest, keyed := TreeKey(r, tree)
	return key, keyed && time.Since(newest) >= Settled
}

// TreeKey: a walk of tree's entries (path, mode, size, time), the newest time, and whether every entry was read.
func TreeKey(r Reader, tree string) (key string, newest time.Time, keyed bool) {
	var b strings.Builder
	n := 0
	var walk func(dir, rel string) bool
	walk = func(dir, rel string) bool {
		entries, err := r.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			info, err := e.Info()
			if n++; err != nil || n > digestLimits.Entries {
				return false
			}
			fmt.Fprintf(&b, "%s/%s %v %d %d\n", rel, e.Name(), info.Mode(), info.Size(), info.ModTime().UnixNano())
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
			if e.IsDir() && !walk(filepath.Join(dir, e.Name()), rel+"/"+e.Name()) {
				return false
			}
		}
		return true
	}
	if !walk(tree, "") {
		return "", time.Time{}, false
	}
	return b.String(), newest, true
}

// Admit adds outside entries that may join c, pass after pass until none: no problem, requirements present, and no new
// problem (duplicates, order). Every other entry gets its reason as a problem.
func (c Catalog) Admit(entries []OutsideEntry) []OutsideEntry {
	out := slices.Clone(entries)
	before := c.catalogProblems()
	pending := map[int]bool{}
	for i, e := range out {
		switch {
		case e.Problems != nil || e.Manifest == nil:
		case c[e.Manifest.ID] != nil:
			out[i].Problems = []string{fmt.Sprintf("extension %s: its id is taken in the catalog", e.ID)}
		default:
			pending[i] = true
		}
	}
	for added := true; added; {
		added = false
		for i := range out {
			m := out[i].Manifest
			if !pending[i] || slices.ContainsFunc(m.Requires, func(id string) bool { return c[id] == nil }) {
				continue
			}
			delete(pending, i)
			c[m.ID] = m
			if more := linesNotIn(c.catalogProblems(), before); more != nil {
				delete(c, m.ID)
				out[i].Problems = more
				continue
			}
			added = true
		}
	}
	for i := range out {
		if !pending[i] {
			continue
		}
		m := out[i].Manifest
		for _, id := range m.Requires {
			if c[id] == nil {
				out[i].Problems = append(out[i].Problems, fmt.Sprintf("extension %s: requires %s, which is not in the catalog", m.ID, id))
			}
		}
	}
	return out
}

func (c Catalog) catalogProblems() []string {
	var out []string
	if _, err := c.Order(c.IDs()); err != nil {
		out = append(out, err.Error())
	}
	out = append(append(out, c.checkAgentsEnv()...), c.checkDeclared()...)
	return append(out, c.checkCommandWords(nil)...)
}

func linesNotIn(after, before []string) []string {
	count := map[string]int{}
	for _, l := range before {
		count[l]++
	}
	var out []string
	for _, l := range after {
		if count[l] > 0 {
			count[l]--
			continue
		}
		out = append(out, l)
	}
	return out
}
