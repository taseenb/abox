package adminfiles

// The harness's admin tree, as its manifest declares it (provides["agent-harness@1"].admin: a folder name and kinds).
// Kept in ~/.abox/DIR, deployed to /etc/abox/DIR-admin; a piece is KINDs/NAME<ext>, started from skeletons/KIND<ext>;
// the harness's render checks the tree (apply.AdminCheck). Nothing here knows a harness by name.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

var pieceName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// treeFileMax: the most one file of the tree may hold to be checked.
const treeFileMax = 8 << 20

// Tree is the box's harness's admin tree. Word is the command word its hints name (harness, or the alias).
type Tree struct {
	Harness  string
	Name     string
	Word     string
	Kinds    map[string]string
	Exts     map[string][]string // a kind of pieces' file extensions, the skeleton's first
	Files    map[string]string   // a single file's kind: its name
	Skels    map[string]string   // each kind's skeleton, relative to the extension's folder
	Source   string
	Deployed string
	ExtDir   string
	Admin    sys.Admin
	AB       *apply.Box

	pieceOf func(rel string) (kind, name string, ok bool)
	answer  *apply.AdminAnswer
}

// LocateTree: the admin tree of harness (an id or alias the box holds), else of the default when it keeps one, else of
// the installed harness that does (a second harness's tree beside a default that keeps none); its hints name word.
func LocateTree(ctx context.Context, e *flow.Env, word, harness string) (*Tree, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	id, err := treeHarness(e.Session.FS, p, harness)
	if err != nil {
		return nil, err
	}
	m := apply.HarnessManifest(e.Session.FS, p, id)
	adm := m.HarnessProfile().Admin
	a, err := e.Admin(ctx, p)
	if err != nil {
		return nil, err
	}
	ab := apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
	name := m.Name
	if name == "" {
		name = m.ID
	}
	t := &Tree{Harness: m.ID, Name: name, Word: word, Kinds: adm.Kinds, Exts: map[string][]string{}, Files: map[string]string{},
		Skels: map[string]string{}, Source: filepath.Join(a.Home, ".abox", adm.Dir),
		Deployed: filepath.Join(p.Etc, adm.Dir+"-admin"), ExtDir: filepath.Join(ab.Src, "extensions", m.ID), Admin: a, AB: ab, pieceOf: adm.Piece}
	for kind := range adm.Kinds {
		if f := adm.File(kind); f != "" {
			t.Files[kind] = f
		} else {
			t.Exts[kind] = adm.Exts(kind)
		}
		t.Skels[kind] = adm.Skeleton(kind)
	}
	return t, nil
}

// treeHarness: the id of the harness whose admin tree LocateTree takes (see there).
func treeHarness(files sys.FS, p box.Paths, harness string) (string, error) {
	held := apply.HarnessesAt(files, p)
	if harness != "" {
		id, known := box.HarnessWord(harness)
		if !known && slices.Contains(held, harness) {
			id, known = harness, true // an id the box holds (an alias's, resolved against the box's catalog)
		}
		if !known {
			return "", flow.Usagef("%s is not a harness. The harnesses: %s", harness, strings.Join(box.HarnessIDs(), ", "))
		}
		m := apply.HarnessManifest(files, p, id)
		if m == nil || !slices.Contains(held, id) {
			return "", fmt.Errorf("%s is not installed on this box. Run sudo abox ext add %s to add it", id, id)
		}
		if m.HarnessProfile().Admin == nil {
			return "", fmt.Errorf("%s keeps no admin files", id)
		}
		return id, nil
	}
	if len(held) == 0 {
		return "", errors.New(apply.NoHarness(files, p, ""))
	}
	for _, id := range held {
		if m := apply.HarnessManifest(files, p, id); m != nil && m.HarnessProfile().Admin != nil {
			return id, nil
		}
	}
	return "", fmt.Errorf("the box's harness (%s) keeps no admin files", held[0])
}

func (t *Tree) single(kind string) string { return t.Files[kind] }

// exts: a kind's file extensions, the skeleton's first.
func (t *Tree) exts(kind string) []string { return t.Exts[kind] }

func (t *Tree) hasSkeleton(kind string) bool {
	_, err := t.AB.S.FS.Lstat(filepath.Join(t.ExtDir, filepath.FromSlash(t.Skels[kind])))
	return err == nil
}

// verbKinds: the kinds a verb takes, sorted; new only those with a skeleton.
func (t *Tree) verbKinds(verb string) []string {
	var out []string
	for kind := range t.Kinds {
		if t.single(kind) == "" && (verb != "new" || t.hasSkeleton(kind)) {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	return out
}

func (t *Tree) singles() []string {
	var out []string
	for kind := range t.Kinds {
		if t.single(kind) != "" {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	return out
}

func (t *Tree) usage(verb string) string {
	out := strings.Join(t.verbKinds(verb), "|") + " NAME"
	if s := t.singles(); verb == "edit" && len(s) > 0 {
		out += ", or " + strings.Join(s, "|")
	}
	return out
}

// Answer: the harness's answer for the tree as it stands, asked once.
func (t *Tree) Answer() *apply.AdminAnswer {
	if t.answer == nil {
		_, t.answer = t.check()
	}
	return t.answer
}

// KindAndName: a verb's kind and name, or why not (usage, the harness's hint, a bad or reserved name).
func (t *Tree) KindAndName(verb string, args []string) (string, string, error) {
	if verb == "edit" && len(args) == 1 && slices.Contains(t.singles(), args[0]) {
		return args[0], "", nil
	}
	if _, known := t.Kinds[args0(args)]; len(args) == 2 && !known {
		if hint := t.Answer().Hints[args[0]]; hint != "" {
			return "", "", errors.New(hint)
		}
	}
	if len(args) != 2 {
		return "", "", flow.Usagef("%s %s takes %s", t.Word, verb, t.usage(verb))
	}
	kind, name := args[0], args[1]
	if !slices.Contains(t.verbKinds(verb), kind) {
		return "", "", flow.Usagef("%s %s: %q is not a kind. It takes %s", t.Word, verb, kind, t.usage(verb))
	}
	if !pieceName.MatchString(name) {
		return "", "", fmt.Errorf("%q is not a %s name. A name has lowercase letters, digits and dashes, 64 at most, and starts with a letter or a digit", name, kind)
	}
	if verb != "remove" && slices.Contains(t.Answer().Reserved[kind], name) {
		return "", "", fmt.Errorf("the %s name %s is reserved by abox or %s. Choose another name", kind, name, t.Name)
	}
	return kind, name, nil
}

func args0(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// Single: kind is one file.
func (t *Tree) Single(kind string) bool { return t.single(kind) != "" }

// Rel: a piece's path below the root: a single file's name, else KINDs/NAME<ext>.
func (t *Tree) Rel(kind, name string) string {
	if f := t.single(kind); f != "" {
		return f
	}
	exts := t.exts(kind)
	for _, e := range exts {
		if rel := kind + "s/" + name + e; t.exists(rel) {
			return rel
		}
	}
	return kind + "s/" + name + exts[0]
}

func (t *Tree) abs(rel string) string { return filepath.Join(t.Source, filepath.FromSlash(rel)) }

// exists: anything at rel counts (the check says what is wrong with it).
func (t *Tree) exists(rel string) bool {
	_, err := t.AB.S.FS.Lstat(t.abs(rel))
	return err == nil
}

// Path: a piece's file in the admin's tree.
func (t *Tree) Path(kind, name string) string { return t.abs(t.Rel(kind, name)) }

// Has: one of the piece's files is there.
func (t *Tree) Has(kind, name string) bool { return len(t.Paths(kind, name)) > 0 }

// Paths: the piece's files that are there (remove deletes them all).
func (t *Tree) Paths(kind, name string) []string {
	var out []string
	if f := t.single(kind); f != "" {
		if t.exists(f) {
			out = append(out, t.abs(f))
		}
		return out
	}
	for _, e := range t.exts(kind) {
		if rel := kind + "s/" + name + e; t.exists(rel) {
			out = append(out, t.abs(rel))
		}
	}
	return out
}

// LockID: HARNESS-KIND-NAME (a single file's: HARNESS-KIND).
func (t *Tree) LockID(kind, name string) string {
	if name == "" {
		return t.Harness + "-" + kind
	}
	return t.Harness + "-" + kind + "-" + name
}

// Skeleton: kind's skeleton with {{name}} filled; empty for a single file with none.
func (t *Tree) Skeleton(kind, name string) ([]byte, error) {
	path := filepath.Join(t.ExtDir, filepath.FromSlash(t.Skels[kind]))
	data, err := t.AB.S.FS.ReadFileLimit(path, treeFileMax)
	if errors.Is(err, fs.ErrNotExist) && t.Single(kind) {
		return []byte{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the skeleton %s: %w", path, err)
	}
	return []byte(strings.ReplaceAll(string(data), "{{name}}", name)), nil
}

// Entries: the tree at root as apply.AdminTree; links are entries, never followed. A missing root is an empty tree.
func (t *Tree) Entries(root string) (*apply.AdminTree, error) {
	out := &apply.AdminTree{Root: root, Entries: []apply.AdminEntry{}}
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := t.AB.S.FS.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && rel == "" {
				return nil
			}
			return fmt.Errorf("cannot read %s: %w", dir, err)
		}
		for _, en := range entries {
			r, at := joinRel(rel, en.Name()), filepath.Join(dir, en.Name())
			switch {
			case en.IsDir():
				out.Entries = append(out.Entries, apply.AdminEntry{Path: r, Kind: "dir"})
				if err := walk(at, r); err != nil {
					return err
				}
			case en.Type().IsRegular():
				data, err := t.AB.S.FS.ReadFileLimit(at, treeFileMax)
				if err != nil {
					return fmt.Errorf("cannot read %s: %w", at, err)
				}
				out.Entries = append(out.Entries, apply.AdminEntry{Path: r, Kind: "file", Content: string(data)})
			default:
				out.Entries = append(out.Entries, apply.AdminEntry{Path: r, Kind: "other"})
			}
		}
		return nil
	}
	return out, walk(root, "")
}

func treeFiles(tree *apply.AdminTree) map[string]string {
	out := map[string]string{}
	for _, e := range tree.Entries {
		if e.Kind == "file" {
			out[e.Path] = e.Content
		}
	}
	return out
}

func joinRel(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

func (t *Tree) check() ([]string, *apply.AdminAnswer) {
	tree, err := t.Entries(t.Source)
	if err != nil {
		return []string{err.Error()}, &apply.AdminAnswer{}
	}
	return t.AB.AdminCheck(tree)
}

// Target: the guided flow's target for a piece, checked as a whole tree after the editor.
func (t *Tree) Target(kind, name string, initial []byte) Target {
	return Target{Path: t.Path(kind, name), LockID: t.LockID(kind, name), Initial: initial, Mode: 0o644,
		Check: func(context.Context, []byte) []string { problems, _ := t.check(); return problems }}
}

// AdminFiles is `abox harness files`: the admin tree's pieces with state, the harness's rows, and problems.
type AdminFiles struct {
	Harness  string           `json:"harness"`
	Source   string           `json:"source"`
	Deployed string           `json:"deployed"`
	Pieces   []apply.AdminRow `json:"pieces"`
	Problems []string         `json:"problems"`

	word, kinds string
}

func (l *AdminFiles) Human(w io.Writer, _ *render.Renderer) {
	tbl := render.Table{}
	tbl.Row("KIND", "NAME", "ORIGIN", "STATE")
	yours := false
	for _, p := range l.Pieces {
		state := p.State
		if state == "" {
			state = "-"
		}
		yours = yours || p.Origin == "you"
		tbl.Row(p.Kind, p.Name, p.Origin, state)
	}
	_ = tbl.Write(w)
	if !yours {
		fmt.Fprintf(w, "none of yours yet. Run abox %s new %s to add one. Yours are kept in %s\n", l.word, l.kinds, l.Source)
	}
	if len(l.Problems) > 0 {
		fmt.Fprintf(w, "%s has problems. sudo abox config sync refuses it until they are fixed:\n", l.Source)
		for _, p := range l.Problems {
			fmt.Fprintf(w, "  %s\n", p)
		}
	}
}

// List: the pieces of the admin's tree and its deployed copy, each applied or not, with the harness's rows.
func (t *Tree) List() (*AdminFiles, error) {
	srcTree, err := t.Entries(t.Source)
	if err != nil {
		return nil, err
	}
	depTree, err := t.Entries(t.Deployed)
	if err != nil {
		return nil, err
	}
	problems, answer := t.AB.AdminCheck(srcTree)
	out := &AdminFiles{Harness: t.Harness, Source: t.Source, Deployed: t.Deployed, Pieces: []apply.AdminRow{}, Problems: []string{},
		word: t.Word, kinds: t.usage("new")}
	if problems != nil {
		out.Problems = problems
	}
	src, dep := pieceFiles(t, srcTree), pieceFiles(t, depTree)
	for key := range joinKeys(src, dep) {
		a, inSrc := src[key]
		b, inDep := dep[key]
		state := "applied"
		switch {
		case !inDep:
			state = "not applied (new)"
		case !inSrc:
			state = "not applied (removed)"
		case a != b:
			state = "not applied (changed)"
		}
		out.Pieces = append(out.Pieces, apply.AdminRow{Kind: key[0], Name: key[1], Origin: "you", State: state})
	}
	out.Pieces = append(out.Pieces, answer.Rows...)
	sort.SliceStable(out.Pieces, func(i, j int) bool {
		a, b := out.Pieces[i], out.Pieces[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if ra, rb := originRank(a.Origin), originRank(b.Origin); ra != rb {
			return ra < rb
		}
		if a.Origin != b.Origin {
			return a.Origin < b.Origin
		}
		return a.Name < b.Name
	})
	return out, nil
}

// originRank: abox's pieces first, then the extensions', then yours.
func originRank(origin string) int {
	switch origin {
	case "abox":
		return 0
	case "you":
		return 2
	}
	return 1
}

func pieceFiles(t *Tree, tree *apply.AdminTree) map[[2]string]string {
	files := treeFiles(tree)
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	out := map[[2]string]string{}
	for _, rel := range rels {
		if kind, name, ok := t.piece(rel); ok {
			out[[2]string{kind, name}] += rel + "\x00" + files[rel] + "\x00"
		}
	}
	return out
}

func joinKeys(a, b map[[2]string]string) map[[2]string]bool {
	out := map[[2]string]bool{}
	for _, m := range []map[[2]string]string{a, b} {
		for k := range m {
			out[k] = true
		}
	}
	return out
}

func (t *Tree) piece(rel string) (string, string, bool) {
	kind, name, ok := t.pieceOf(rel)
	if !ok || t.Single(kind) {
		return "", "", false
	}
	return kind, name, true
}
