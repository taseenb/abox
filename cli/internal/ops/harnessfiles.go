package ops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/render"
)

// The harness's admin tree for the web: planned in a private copy (a script also passes `node --check`), applied under
// the piece's adminfiles lock and the apply lock; one that never started puts the piece back.
func init() {
	register(
		&Op{Name: "harness.files_list", Root: true, Harness: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(harnessFilesList)},
		&Op{Name: "harness.files_read", Root: true, Harness: true, Timeout: time.Minute, Decode: strict[PieceArgs], Run: typed(harnessFilesRead)},
		&Op{Name: "harness.files_write", Write: true, Root: true, Sensitive: true, Plan: true, Harness: true, Timeout: configTimeout,
			Decode: strict[PieceWriteArgs], Run: typed(harnessFilesWrite), AuditArgs: pieceAudit},
		&Op{Name: "harness.files_remove", Write: true, Root: true, Sensitive: true, Plan: true, Harness: true, Timeout: configTimeout,
			Decode: strict[PieceRemoveArgs], Run: typed(harnessFilesRemove), AuditArgs: pieceAudit},
	)
}

func adminTree(ctx context.Context, d Deps) (*adminfiles.Tree, error) {
	t, err := adminfiles.LocateTree(ctx, d.env(), "harness files", "")
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return t, nil
}

func harnessFilesList(ctx context.Context, d Deps, _ NoArgs) (*adminfiles.AdminFiles, error) {
	t, err := adminTree(ctx, d)
	if err != nil {
		return nil, err
	}
	return t.List()
}

// PieceArgs names a piece by kind and name (none for a single file).
type PieceArgs struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type piece struct {
	kind, name, rel, ext string
}

// pieceOf: strict also refuses the names the harness reserves.
func pieceOf(t *adminfiles.Tree, a PieceArgs, strict bool) (piece, error) {
	if _, known := t.Kinds[a.Kind]; !known {
		if hint := t.Answer().Hints[a.Kind]; hint != "" {
			return piece{}, Refused("%s", hint)
		}
		kinds := slices.Sorted(maps.Keys(t.Kinds))
		return piece{}, BadRequest("kind is one of %s", strings.Join(kinds, ", "))
	}
	if f := t.Files[a.Kind]; f != "" {
		if a.Name != "" && a.Name != f {
			return piece{}, BadRequest("%s has no name. It is always %s", a.Kind, f)
		}
		return piece{kind: a.Kind, rel: f}, nil
	}
	name, ext := a.Name, ""
	for _, x := range t.Exts[a.Kind] {
		if base, ok := strings.CutSuffix(a.Name, x); ok {
			name, ext = base, x
		}
	}
	if !box.PieceName.MatchString(name) {
		return piece{}, BadRequest("%s is not a %s name. A name has lowercase letters, digits and dashes, 64 at most", quotedName(name), a.Kind)
	}
	if strict && slices.Contains(t.Answer().Reserved[a.Kind], name) {
		return piece{}, BadRequest("the %s name %s is reserved by abox or %s. Choose another name", a.Kind, name, t.Name)
	}
	rel := t.Rel(a.Kind, name)
	if ext != "" {
		rel = a.Kind + "s/" + name + ext
	}
	return piece{kind: a.Kind, name: name, rel: rel, ext: ext}, nil
}

func (p piece) what() string {
	if p.name == "" {
		return p.rel
	}
	return p.kind + " " + p.name
}

func treeAbs(t *adminfiles.Tree, rel string) string {
	return filepath.Join(t.Source, filepath.FromSlash(rel))
}

func treeHas(d Deps, path string) bool {
	_, err := d.S.FS.Lstat(path)
	return err == nil
}

type PieceText struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Text   string `json:"text"`
	Bytes  int    `json:"bytes"`
}

func harnessFilesRead(ctx context.Context, d Deps, args PieceArgs) (*PieceText, error) {
	t, err := adminTree(ctx, d)
	if err != nil {
		return nil, err
	}
	pc, err := pieceOf(t, args, false)
	if err != nil {
		return nil, err
	}
	file := treeAbs(t, pc.rel)
	out := &PieceText{Kind: pc.kind, Name: pc.name, Path: file}
	info, err := d.S.FS.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		skel, err := t.Skeleton(pc.kind, pc.name)
		out.Text = string(skel)
		return out, err
	case err != nil:
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	case !info.Mode().IsRegular():
		return nil, Refused("%s is a link or a directory, not a plain file. Edit it in a terminal instead", file)
	}
	data, err := d.S.FS.ReadFileLimit(file, box.AdminFileLimit+1)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	if len(data) > box.AdminFileLimit {
		return nil, Refused("%s is larger than %d KiB. Edit it in a terminal instead", file, box.AdminFileLimit>>10)
	}
	if !utf8.Valid(data) {
		return nil, Refused("%s is not UTF-8 text. Edit it in a terminal instead", file)
	}
	out.Exists, out.Text, out.Bytes = true, string(data), len(data)
	return out, nil
}

type PieceWriteArgs struct {
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	Text   *string `json:"text"`
	Step   string  `json:"step"`
	Digest string  `json:"digest"`
}

type PieceRemoveArgs struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

type pieceChange struct {
	piece
	text   []byte
	remove []string
}

func (c pieceChange) touches() []string {
	if c.text != nil {
		return []string{c.rel}
	}
	return c.remove
}

func under(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }

func harnessFilesWrite(ctx context.Context, d Deps, args PieceWriteArgs) (any, error) {
	if args.Text == nil {
		return nil, BadRequest("text is the piece's whole text")
	}
	if len(*args.Text) > box.AdminFileLimit {
		return nil, BadRequest("text is larger than %d KiB", box.AdminFileLimit>>10)
	}
	t, err := adminTree(ctx, d)
	if err != nil {
		return nil, err
	}
	pc, err := pieceOf(t, PieceArgs{Kind: args.Kind, Name: args.Name}, true)
	if err != nil {
		return nil, err
	}
	return plannedPiece(ctx, d, t, args.Step, args.Digest, pieceChange{piece: pc, text: []byte(*args.Text)})
}

func harnessFilesRemove(ctx context.Context, d Deps, args PieceRemoveArgs) (any, error) {
	t, err := adminTree(ctx, d)
	if err != nil {
		return nil, err
	}
	pc, err := pieceOf(t, PieceArgs{Kind: args.Kind, Name: args.Name}, false)
	if err != nil {
		return nil, err
	}
	var there []string
	for _, path := range t.Paths(pc.kind, pc.name) {
		if rel, _ := filepath.Rel(t.Source, path); pc.ext == "" || filepath.ToSlash(rel) == pc.rel {
			there = append(there, filepath.ToSlash(rel))
		}
	}
	if there == nil {
		return nil, Refused("you have no %s. harness.files_list lists your files", pc.what())
	}
	return plannedPiece(ctx, d, t, args.Step, args.Digest, pieceChange{piece: pc, remove: there})
}

func plannedPiece(ctx context.Context, d Deps, t *adminfiles.Tree, step, digest string, c pieceChange) (any, error) {
	switch step {
	case StepPlan:
		if digest != "" {
			return nil, BadRequest("digest is for step apply only")
		}
		p, digest, err := planPiece(ctx, d, t, c, true)
		if err != nil {
			return nil, err
		}
		res := &Planned{Plan: p}
		if p.Valid {
			res.Digest = digest
		}
		return res, nil
	case StepApply:
		if digest == "" {
			return nil, BadRequest("step apply needs the digest of its plan")
		}
		return applyPiece(ctx, d, t, digest, c)
	}
	return nil, BadRequest("step is plan or apply")
}

var auditWord = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63}$`)

// pieceAudit names only strings a kind, name and step can be, and the text's size, never the text.
func pieceAudit(args any) map[string]any {
	var out map[string]any
	switch a := args.(type) {
	case PieceWriteArgs:
		out = map[string]any{"kind": a.Kind, "name": a.Name, "step": a.Step}
		if a.Text != nil {
			out["bytes"] = len(*a.Text)
		}
	case PieceRemoveArgs:
		out = map[string]any{"kind": a.Kind, "name": a.Name, "step": a.Step}
	default:
		return nil
	}
	for _, k := range []string{"kind", "name"} {
		if v, _ := out[k].(string); v != "" && !auditWord.MatchString(v) {
			delete(out, k)
		}
	}
	if s := out["step"]; s != StepPlan && s != StepApply {
		delete(out, "step")
	}
	return out
}

func quotedName(s string) string {
	s = render.Safe(s)
	if len(s) > 64 {
		cut := 64
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return strconv.Quote(s)
}
