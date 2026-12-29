package ext

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Reader interface {
	ReadDir(path string) ([]fs.DirEntry, error)
	ReadFile(path string) ([]byte, error)
	Lstat(path string) (fs.FileInfo, error)
	ReadTree(dir string, limits sys.TreeLimits) ([]sys.TreeEntry, error)
}

type Catalog map[string]*Manifest

func (c Catalog) IDs() []string { return sortedKeys(c) }

func Load(r Reader, dir, origin string) (Catalog, []string) {
	cat := Catalog{}
	entries, err := r.ReadDir(dir)
	if err != nil {
		return cat, nil
	}
	var problems []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, lines, found := loadOne(r, filepath.Join(dir, e.Name()), e.Name(), origin, origin != OriginAbox)
		switch {
		case !found:
		case lines != nil:
			problems = append(problems, lines...)
		default:
			cat[m.ID] = m
		}
	}
	for _, id := range cat.IDs() {
		for _, r := range cat[id].Requires {
			if cat[r] == nil {
				problems = append(problems, fmt.Sprintf("extension %s: requires %s, which is not in the catalog", id, r))
			}
		}
	}
	if _, err := cat.Order(cat.IDs()); err != nil {
		problems = append(problems, err.Error())
	}
	problems = append(problems, cat.checkAgentsEnv()...)
	problems = append(problems, cat.checkDeclared()...)
	harnesses, reserved := cat.Harnesses(), cat.reservedHomes()
	if origin != OriginAbox {
		harnesses, reserved = box.HarnessIDs(), box.Harnesses().ReservedHome
	}
	problems = append(problems, cat.checkHarnessIDs(harnesses)...)
	problems = append(problems, cat.checkHarnessEtc(harnesses)...)
	problems = append(problems, cat.checkReservedHome(reserved)...)
	return cat, problems
}

// loadOne: name must be the folder's id ("" outside). skills also reads skill folders: abox's own are checked by tests
// and Validate, not at each load.
func loadOne(r Reader, folder, name, origin string, skills bool) (m *Manifest, problems []string, found bool) {
	label := name
	if label == "" {
		label = filepath.Base(folder)
	}
	data, err := r.ReadFile(filepath.Join(folder, ManifestFile))
	if err != nil {
		return nil, nil, false
	}
	if info, err := r.Lstat(filepath.Join(folder, ManifestFile)); err != nil || !info.Mode().IsRegular() {
		return nil, []string{fmt.Sprintf("extension %s: %s is not a regular file", label, ManifestFile)}, true
	}
	// the decode's lines name the id the rules' lines name, when a lenient read finds one
	top := peek(data)
	if name == "" && top.id != "" {
		label = top.id
	}
	// an abox outside the manifest's range: the first problem, whatever else it has (keys a newer abox reads)
	var outside []string
	if refusal := AboxOutside(top.abox, releaseVersion()); refusal != "" {
		outside = place(data, folder, []string{fmt.Sprintf("extension %s: %s", label, refusal)})
	}
	var undecoded []string // the decode's problems: the rules still run on what decoded leniently, in the same round
	var format *FormatError
	if m, err = Parse(data, folder); errors.As(err, &format) {
		return nil, []string{fmt.Sprintf("extension %s: %s", label, err)}, true
	} else if err != nil {
		undecoded = outside
		for _, line := range strings.Split(err.Error(), "\n") {
			undecoded = append(undecoded, fmt.Sprintf("extension %s: %s", label, line))
		}
		if m = lenient(data, folder); m == nil {
			return nil, undecoded, true
		}
	}
	m.Origin = origin
	if name == "" && m.ID != "" {
		label = m.ID
	}
	m.applyCompose(r)
	m.applyPage(r)
	m.applyEntry(r)
	if entries, err := r.ReadDir(filepath.Join(folder, "skills")); err == nil {
		for _, e := range entries {
			m.Skills = append(m.Skills, e.Name())
		}
		sort.Strings(m.Skills)
	}
	has := payload(r, folder)
	problems = place(data, folder, append(m.Check(label, has), m.checkNodePrograms(r, label, has)...))
	problems = append(problems, place(data, folder, m.checkIcon(r, label, has))...)
	if undecoded != nil {
		return nil, append(undecoded, problems...), true
	}
	// a provider built for a newer contract revision: refused first, after the abox range; an older one: a warning
	refusals, warnings := m.checkRevisions(label)
	m.Warnings = warnings
	problems = append(append(outside, place(data, folder, refusals)...), problems...)
	if problems == nil {
		problems = append(m.checkCompose(), m.checkPluginConfigs(r)...)
	}
	if problems == nil && skills {
		problems = append(m.checkHooks(r), m.checkSkills(r)...)
	}
	return m, problems, true
}

// payload: whether rel is a regular file of folder's tree that ships to the box (no path out, not the author's tooling).
func payload(r Reader, folder string) Payload {
	return func(rel string) bool {
		info, err := r.Lstat(filepath.Join(folder, filepath.FromSlash(rel)))
		return err == nil && info.Mode().IsRegular() && !strings.Contains(rel, "..") && !AuthorTooling(rel) // never shipped
	}
}

// checkAgentsEnv: no two extensions set the same variable for the agents (which won would depend on the order).
func (c Catalog) checkAgentsEnv() []string {
	var problems []string
	setBy := map[string]string{}
	// a harness's or a repo host's env_prefixes: what it reads, which no other extension sets
	type reader struct{ id, role string }
	prefixes := map[string]reader{}
	for _, id := range c.Harnesses() {
		for _, pre := range c[id].HarnessProfile().EnvPrefixes {
			prefixes[pre] = reader{id, "the harness"}
		}
	}
	for _, id := range c.ProvidersOf(RepoHostContract) {
		for _, pre := range c[id].Provides[RepoHostContract].EnvPrefixes {
			prefixes[pre] = reader{id, "the repo host"}
		}
	}
	for _, id := range c.IDs() {
		a := c[id].Agents
		if a == nil {
			continue
		}
		for _, name := range sortedKeys(a.Env) {
			for _, pre := range sortedKeys(prefixes) {
				if r := prefixes[pre]; strings.HasPrefix(name, pre) && r.id != id {
					problems = append(problems, fmt.Sprintf("extension %s: agents.env.%s starts with %s, which %s %s reads (its env_prefixes)", id, name, pre, r.role, r.id))
				}
			}
			if other, ok := setBy[name]; ok {
				problems = append(problems, fmt.Sprintf("extension %s: agents.env.%s is set by %s too", id, name, other))
				continue
			}
			setBy[name] = id
		}
	}
	return problems
}

// Order: each id after what it requires (ties by id); fails naming a missing id or requirement or a cycle. Removals run
// in reverse.
func (c Catalog) Order(ids []string) ([]string, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if c[id] == nil {
			return nil, fmt.Errorf("extension %s is not in the catalog", id)
		}
		want[id] = true
	}
	for _, id := range sortedKeys(want) {
		for _, r := range c[id].Requires {
			if !want[r] {
				return nil, fmt.Errorf("extension %s requires %s. Add that extension too", id, r)
			}
		}
	}
	var out []string
	state := map[string]int{}
	// path: the ids being visited, each with its dependency on the next
	var path []dependency
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case 2:
			return nil
		case 1:
			i := slices.IndexFunc(path, func(d dependency) bool { return d.from == id })
			words := make([]string, 0, len(path)-i)
			for _, d := range path[i:] {
				words = append(words, d.String())
			}
			return fmt.Errorf("extensions depend on each other in a cycle: %s", strings.Join(words, ", "))
		}
		state[id] = 1
		for _, d := range c.dependencies(id) {
			path = append(path, d)
			if err := visit(d.on); err != nil {
				return err
			}
			path = path[:len(path)-1]
		}
		state[id] = 2
		out = append(out, id)
		return nil
	}
	for _, id := range sortedKeys(want) {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type dependency struct {
	from, on string
}

func (d dependency) String() string { return d.from + " requires " + d.on }

func (c Catalog) dependencies(id string) []dependency {
	var out []dependency
	for _, r := range slices.Sorted(slices.Values(c[id].Requires)) {
		out = append(out, dependency{from: id, on: r})
	}
	return out
}

func (c Catalog) Dependents(id string, installed State) []string {
	var out []string
	for _, other := range installed.IDs() {
		if m := RecordedOr(installed[other], c[other]); m != nil && other != id {
			for _, r := range m.Requires {
				if r == id {
					out = append(out, other)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}
