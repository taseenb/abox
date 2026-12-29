package apply

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's admin tree: `config sync` reads ~/.abox/DIR (the harness's admin.dir), has the harness's render check
// it, deploys it to /etc/abox/DIR-admin (root's, staged then swapped), and every later render takes the deployed copy.
// Nothing here knows a harness by name.

// AdminTree is the admin's tree as a render takes it: Root names it in problems; entries are slash paths below it with
// their kind (file, dir, other) and a file's text; Plugins are the recorded extensions' plugins (names the harness may
// reserve, origins for its listing); Deployed, for the listing only, the deployed copy's files.
type AdminTree struct {
	Root     string            `json:"root"`
	Entries  []AdminEntry      `json:"entries"`
	Plugins  []AdminPlugin     `json:"plugins"`
	Deployed map[string]string `json:"deployed,omitempty"`
}

type AdminEntry struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Content string `json:"content,omitempty"`
}

type AdminPlugin struct {
	Name string `json:"name"`
	Ext  string `json:"ext"`
}

// AdminAnswer is what only the harness knows of its admin tree: listing rows its files do not give, names reserved by
// kind, and a hint for a word that is no kind.
type AdminAnswer struct {
	Rows     []AdminRow          `json:"rows"`
	Reserved map[string][]string `json:"reserved"`
	Hints    map[string]string   `json:"hints"`
}

// AdminRow is a listing line: a piece's kind, name, origin (abox, an extension id, or you) and state.
type AdminRow struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Origin string `json:"origin"`
	State  string `json:"state,omitempty"`
}

// AdminSet is an admin tree read from Root (editor droppings left out); empty when Root is missing.
type AdminSet struct {
	Root    string
	Entries []box.TreeEntry
}

// Files returns the set's files by path.
func (s *AdminSet) Files() []box.TreeEntry {
	var out []box.TreeEntry
	if s == nil {
		return nil
	}
	for _, e := range s.Entries {
		if e.Kind == box.EntryFile {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Tree returns the set as a render takes it.
func (s *AdminSet) Tree() *AdminTree {
	out := &AdminTree{Root: s.Root, Entries: []AdminEntry{}}
	for _, e := range s.Entries {
		kind := "other"
		switch e.Kind {
		case box.EntryFile:
			kind = "file"
		case box.EntryDir:
			kind = "dir"
		}
		out.Entries = append(out.Entries, AdminEntry{Path: e.Path, Kind: kind, Content: string(e.Data)})
	}
	return out
}

var ErrAdminInvalid = errors.New("your admin files have problems, so nothing was deployed")

// harnessAdmin: the box's harness's admin block from its installed record, else the release manifest; nil when none.
func (b *Box) harnessAdmin() *ext.Admin {
	if m := b.adminHarness(); m != nil {
		return m.HarnessProfile().Admin
	}
	return nil
}

// adminHarness: the harness whose admin tree is the box's (the admin's ~/.abox/DIR, deployed to /etc/abox/DIR-admin,
// kept by config sync and the backup): the default when it keeps one, else the first of the configuration's other
// harnesses that does (one release harness keeps one); nil none.
func (b *Box) adminHarness() *ext.Manifest {
	id := harnessOfID(b.S.FS, b.P, b.configuredHarness())
	in, _ := box.LoadInstance(b.S.FS, b.P.Instance)
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	m := ext.ActiveHarness(in, id)
	if m == nil && ext.IsHarness(cat[id]) {
		m = cat[id]
	}
	if m != nil && m.HarnessProfile().Admin != nil {
		return m
	}
	return otherAdminHarness(b.S.FS, b.P, cat, id)
}

// AdminDeployed is the deployed copy, /etc/abox/DIR-admin ("" without one).
func (b *Box) AdminDeployed() string {
	if a := b.harnessAdmin(); a != nil {
		return adminDeployedDir(b.P, a)
	}
	return ""
}

// AdminDirOf is the box's harness's admin.dir ("" when it keeps none, or with no harness). A box whose deployed
// configuration names none has none; before its first deploy (no deployed configuration yet), the planned
// configuration's harness's (AdminDirFor, the admin's home from instance.json): never the release's default, so a box
// installed with no harness has no admin tree.
func AdminDirOf(files sys.FS, p box.Paths) string { return AdminDirFor(files, p, "") }

// AdminDirs lists the release harnesses' admin.dir values, sorted.
func AdminDirs(files sys.FS, p box.Paths) []string {
	cat, _ := Catalog(files, p.Tree, p)
	var out []string
	for _, id := range cat.Harnesses() {
		if a := cat[id].HarnessProfile().Admin; a != nil && !slices.Contains(out, a.Dir) {
			out = append(out, a.Dir)
		}
	}
	slices.Sort(out)
	return out
}

// AdminSourceOf is the admin's tree below home, ~/.abox/DIR ("" without one).
func AdminSourceOf(files sys.FS, p box.Paths, home string) string {
	if dir := AdminDirFor(files, p, home); dir != "" {
		return filepath.Join(home, ".abox", dir)
	}
	return ""
}

// ReadAdmin reads the tree at dir unchecked; problems only when it cannot be a tree (not a directory, over limits).
func (b *Harness) ReadAdmin(dir string) (*AdminSet, []string, error) {
	list, problems, err := ReadAdminTree(b.S.FS, dir, box.AdminEntriesLimit, box.AdminTotalLimit,
		fmt.Sprintf("more than %d files or %d MiB", box.AdminEntriesLimit, box.AdminTotalLimit>>20))
	if err != nil || problems != nil {
		return nil, problems, err
	}
	return &AdminSet{Root: dir, Entries: list}, nil, nil
}

// ReadAdminTree reads an admin tree as root, unchecked, never following a link; nil when absent, problems when it
// cannot be a tree. Editor droppings are skipped.
func ReadAdminTree(fsys sys.FS, dir string, entries int, bytes int64, over string) ([]box.TreeEntry, []string, error) {
	info, err := fsys.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("cannot read %s: %w", dir, err)
	case !info.IsDir():
		return nil, []string{dir + ": must be a directory"}, nil
	}
	read, err := fsys.ReadTree(dir, sys.TreeLimits{Entries: entries + 1, Bytes: bytes + 1})
	if errors.Is(err, sys.ErrTreeLimit) {
		return nil, []string{dir + ": " + over}, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	list := make([]box.TreeEntry, 0, len(read))
	for _, e := range read {
		if !e.Mode.IsDir() && box.EditorDropping(path.Base(e.Name)) {
			continue
		}
		kind := box.EntryOther
		switch {
		case e.Mode.IsDir():
			kind = box.EntryDir
		case e.Mode.IsRegular() && e.Link == "" && e.Data != nil:
			kind = box.EntryFile
		case e.Mode.IsRegular() && e.Link == "" && e.Size == 0:
			kind = box.EntryFile
		}
		list = append(list, box.TreeEntry{Path: e.Name, Kind: kind, Data: e.Data})
	}
	return list, nil, nil
}

// CheckAdmin: the harness's render problems that name the admin tree; nil for none or without a render.
func (b *Harness) CheckAdmin(source string, set *AdminSet) []string {
	h, err := b.renderFileWith(source, b.withPlugins(set.Tree()))
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, p := range h.R.Problems {
		if p == set.Root || strings.HasPrefix(p, set.Root+"/") || strings.HasPrefix(p, set.Root+":") {
			out = append(out, p)
		}
	}
	return out
}

func (b *Harness) withPlugins(tree *AdminTree) *AdminTree {
	tree.Plugins = []AdminPlugin{}
	for _, p := range b.ExtensionPlugins() {
		tree.Plugins = append(tree.Plugins, AdminPlugin{Name: p.Name, Ext: p.Ext})
	}
	return tree
}

// AdminCheck renders the deployed configuration with the admin tree (and the deployed files, for its own rows' states),
// checked as the apply checks it (checkRendered), plus the harness's admin answer (never nil).
func (b *Harness) AdminCheck(admin *AdminTree) ([]string, *AdminAnswer) {
	admin.Deployed = map[string]string{}
	for _, f := range b.deployedAdmin().Files() {
		admin.Deployed[f.Path] = string(f.Data)
	}
	h, err := b.renderFileWith(b.P.ConfigDeployed, b.withPlugins(admin))
	answer := h.R.Admin
	if answer == nil {
		answer = &AdminAnswer{}
	}
	if err != nil {
		return []string{err.Error()}, answer
	}
	if h.ID == "" {
		return nil, answer
	}
	return b.checkRendered(h.ID, h.R), answer
}

// sourceAdmin: the admin tree to deploy (nil without a source), refused with its problems.
func (b *Harness) sourceAdmin(config string) (*AdminSet, error) {
	set, problems, err := b.readSourceAdmin(config)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		b.say(problems)
		return nil, ErrAdminInvalid
	}
	return set, nil
}

func (b *Harness) readSourceAdmin(config string) (*AdminSet, []string, error) {
	if b.AdminSource == "" {
		return nil, nil, nil
	}
	set, problems, err := b.ReadAdmin(b.AdminSource)
	if err != nil || problems != nil {
		return nil, problems, err
	}
	if len(set.Entries) == 0 {
		return set, nil, nil
	}
	if problems := b.CheckAdmin(config, set); problems != nil {
		return nil, problems, nil
	}
	return set, nil, nil
}

func (b *Harness) deployedAdmin() *AdminSet { return b.adminSetAt(b.AdminDeployed()) }

// adminSetAt: the deployed admin tree at dir (an unreadable one: its folder alone; "": none).
func (b *Harness) adminSetAt(dir string) *AdminSet {
	if dir == "" {
		return &AdminSet{}
	}
	set, problems, err := b.ReadAdmin(dir)
	if err != nil || problems != nil {
		return &AdminSet{Root: dir}
	}
	return set
}

func (b *Harness) adminPlan(src *AdminSet) *PlanAdmin {
	p := &PlanAdmin{Source: b.AdminSource, Present: len(src.Files()) > 0, Changes: []PlanLayerChange{}}
	for _, c := range AdminChanges(b.deployedAdmin(), src, b.harnessAdmin()) {
		if parts := strings.SplitN(c, " ", 3); len(parts) == 3 {
			p.Changes = append(p.Changes, PlanLayerChange{Op: parts[0], Kind: parts[1], Name: parts[2]})
		}
	}
	return p
}

// AdminChanges lists the pieces that differ between two sets as "OP KIND NAME" (+ added, - removed, ~ changed), sorted.
func AdminChanges(old, new *AdminSet, adm *ext.Admin) []string {
	if adm == nil {
		return nil
	}
	pieces := func(s *AdminSet) map[string]string {
		out := map[string]string{}
		for _, f := range s.Files() {
			if kind, name, ok := adm.Piece(f.Path); ok {
				out[kind+" "+name] += f.Path + "\x00" + string(f.Data) + "\x00"
			}
		}
		return out
	}
	before, after := pieces(old), pieces(new)
	names := map[string]bool{}
	for k := range before {
		names[k] = true
	}
	for k := range after {
		names[k] = true
	}
	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var out []string
	for _, k := range sorted {
		a, inOld := before[k]
		c, inNew := after[k]
		switch {
		case !inOld:
			out = append(out, "+ "+k)
		case !inNew:
			out = append(out, "- "+k)
		case a != c:
			out = append(out, "~ "+k)
		}
	}
	return out
}

func sameFiles(a, b []box.TreeEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path != b[i].Path || !bytes.Equal(a[i].Data, b[i].Data) {
			return false
		}
	}
	return true
}

// DeployAdmin writes the set as the deployed copy (staged, then swapped); an empty set removes it.
func (b *Harness) DeployAdmin(set *AdminSet) error {
	dest := b.AdminDeployed()
	if dest == "" {
		return nil
	}
	files := set.Files()
	if len(files) == 0 {
		if _, err := b.S.FS.Lstat(dest); err == nil {
			if err := b.S.FS.RemoveAll(dest); err != nil {
				return err
			}
			b.Info("removed your admin files from %s", dest)
		}
		return nil
	}
	if sameFiles(b.deployedAdmin().Files(), files) {
		b.Info("your admin files are up to date: %s", dest)
		return nil
	}
	if err := b.replaceTree(dest, dest+".new", dest+".old", files); err != nil {
		return err
	}
	b.Info("deployed your admin files to %s", dest)
	return nil
}

// replaceTree writes files at stage and puts it in dest's place. When that fails, the tree before is at dest again.
func (b *Box) replaceTree(dest, stage, old string, files []box.TreeEntry) error {
	for _, d := range []string{stage, old} {
		if err := b.S.FS.RemoveAll(d); err != nil {
			return err
		}
	}
	if err := b.writeTree(stage, files); err != nil {
		_ = b.S.FS.RemoveAll(stage)
		return err
	}
	if _, err := b.S.FS.Lstat(dest); err == nil {
		if err := b.S.FS.Rename(dest, old); err != nil {
			return err
		}
	}
	if err := b.S.FS.Rename(stage, dest); err != nil {
		if _, lerr := b.S.FS.Lstat(old); lerr == nil {
			_ = b.S.FS.Rename(old, dest)
		}
		_ = b.S.FS.RemoveAll(stage)
		return err
	}
	return b.S.FS.RemoveAll(old)
}

func (b *Box) writeTree(dir string, files []box.TreeEntry) error {
	if err := b.EnsureRootDir(dir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := b.ensureRootDirs(dir, filepath.Dir(target)); err != nil {
			return err
		}
		if err := b.WriteRoot(target, f.Data, 0o444); err != nil {
			return err
		}
	}
	return nil
}

func (b *Box) ensureRootDirs(top, dir string) error {
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == "." {
		return err
	}
	cur := top
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if err := b.EnsureRootDir(cur, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// CheckScripts runs `node --check` on each JavaScript file of the admin tree as the agents' account, in a private copy
// with {"type":"module"} beside them (harnesses load scripts as modules; other files are the render's to check).
func (b *Harness) CheckScripts(files []box.TreeEntry) error {
	var scripts []box.TreeEntry
	for _, f := range files {
		if f.Kind == box.EntryFile && strings.HasSuffix(f.Path, ".js") {
			scripts = append(scripts, f)
		}
	}
	if len(scripts) == 0 {
		return nil
	}
	dir, err := b.S.FS.MkdirTemp(b.S.Getenv("TMPDIR"), "abox-script-check-*")
	if err != nil {
		return err
	}
	defer func() { _ = b.S.FS.RemoveAll(dir) }()
	if err := b.S.FS.Chmod(dir, 0o755); err != nil {
		return err
	}
	if err := b.S.FS.WriteFile(filepath.Join(dir, "package.json"), []byte("{\"type\":\"module\"}\n"), 0o444); err != nil {
		return err
	}
	failed := false
	for i, f := range scripts {
		file := filepath.Join(dir, fmt.Sprintf("%d-%s", i, filepath.Base(f.Path)))
		if err := b.S.FS.WriteFile(file, f.Data, 0o444); err != nil {
			return err
		}
		var out bytes.Buffer
		if res, err := b.AsAgents(&out, &out, "node", "--check", file); err != nil || !res.OK() {
			failed = true
			fmt.Fprintf(b.S.Err, "%s: node --check failed:\n%s\n", filepath.Join(b.AdminSource, f.Path),
				strings.TrimRight(strings.ReplaceAll(out.String(), file, f.Path), "\n"))
		}
	}
	if failed {
		return ErrAdminInvalid
	}
	return nil
}

// adminSuspects: words added when a harness does not answer: the deployed admin files are the first suspects.
func (b *Harness) adminSuspects() string {
	set := b.deployedAdmin()
	if len(set.Files()) == 0 {
		return ""
	}
	return ". Your admin files in " + set.Root + " are the most likely cause"
}
