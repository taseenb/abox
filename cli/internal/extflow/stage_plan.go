package extflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// planWith is config sync's plan with m added as if staged into the catalog; nothing is written.
func planWith(ctx context.Context, e Env, v *View, m *ext.Manifest, catalog, entry string, opts *box.Object) (*apply.Plan, error) {
	a, err := e.admin(ctx)
	if err != nil {
		return nil, err
	}
	data, err := e.S.FS.ReadFile(a.File)
	if err != nil {
		return nil, fmt.Errorf("no admin configuration at %s. Run the installer first", a.File)
	}
	cat := maps.Clone(v.Cat)
	cat[m.ID] = m
	next, err := WithExtension(data, cat, m.ID, opts)
	if err != nil {
		return nil, fmt.Errorf("could not plan with %s: %w", a.File, err)
	}
	q := e.S
	q.FS = stagedView{FS: e.S.FS, catalog: filepath.Clean(catalog), id: m.ID, entry: entry}
	q.Out = io.Discard
	b := apply.New(ctx, q, e.P, e.Root)
	b.AdminSource, b.PromptsSource = apply.AdminSourceOf(e.S.FS, e.P, a.Home), apply.PromptsSourceOf(a.Home)
	engine.UseExtensions(ctx, b)
	dir, err := e.S.FS.MkdirTemp(e.S.Getenv("TMPDIR"), "abox-ext-plan-*")
	if err != nil {
		return nil, fmt.Errorf("could not make a temporary folder: %w", err)
	}
	defer func() { _ = e.S.FS.RemoveAll(dir) }()
	staged := filepath.Join(dir, "config.json")
	if err := e.S.FS.CreateFile(staged, next, 0o600); err != nil {
		return nil, fmt.Errorf("could not stage the configuration: %w", err)
	}
	return b.PlanStaged(a.File, staged), nil
}

// WithExtension: the admin's config with id and its requirements; an outside add's plan and apply both use it.
func WithExtension(data []byte, cat ext.Catalog, id string, opts *box.Object) ([]byte, error) {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, errors.New("it is not valid JSON")
	}
	cfg := box.EditConfig(doc)
	if !cfg.IsObject() {
		return nil, errors.New("it is not a JSON object")
	}
	exts, ok := cfg.Extensions()
	if !ok {
		return nil, errors.New("the extensions key is not an object")
	}
	cfg.SettleHarness() // the harness there stays the default when the file names none yet
	obj := box.NewObject()
	if old, there := exts.Get(id); there {
		if o, ok := old.(*box.Object); ok {
			obj = o
		}
	}
	for _, k := range opts.Keys() {
		value, _ := opts.Get(k)
		obj.Set(k, value)
	}
	cfg.SetExtension(id, obj)
	RequireIn(exts, cat, id)
	cfg.SettleHarness()
	return box.Format(doc), nil
}

// RequireIn adds what id requires to exts, recursively, returning the extensions added.
func RequireIn(exts *box.Object, cat ext.Catalog, id string) []string {
	var added []string
	var need func(id string)
	need = func(id string) {
		if cat[id] == nil {
			return
		}
		for _, req := range cat[id].Requires {
			if _, there := exts.Get(req); !there {
				exts.Set(req, box.NewObject())
				added = append(added, req)
			}
			need(req)
		}
	}
	need(id)
	return added
}

type stagedView struct {
	sys.FS
	catalog, id, entry string
}

func (s stagedView) at(p string) string {
	p = filepath.Clean(p)
	dest := filepath.Join(s.catalog, s.id)
	if p == dest {
		return s.entry
	}
	if rest, ok := strings.CutPrefix(p, dest+string(filepath.Separator)); ok {
		return filepath.Join(s.entry, rest)
	}
	return p
}

func (s stagedView) ReadFile(p string) ([]byte, error) { return s.FS.ReadFile(s.at(p)) }
func (s stagedView) ReadFileLimit(p string, limit int64) ([]byte, error) {
	return s.FS.ReadFileLimit(s.at(p), limit)
}
func (s stagedView) Open(p string) (io.ReadSeekCloser, error) { return s.FS.Open(s.at(p)) }
func (s stagedView) Stat(p string) (fs.FileInfo, error)       { return s.FS.Stat(s.at(p)) }
func (s stagedView) Lstat(p string) (fs.FileInfo, error)      { return s.FS.Lstat(s.at(p)) }
func (s stagedView) Readlink(p string) (string, error)        { return s.FS.Readlink(s.at(p)) }
func (s stagedView) ReadTree(dir string, limits sys.TreeLimits) ([]sys.TreeEntry, error) {
	return s.FS.ReadTree(s.at(dir), limits)
}

func (s stagedView) ReadDir(p string) ([]fs.DirEntry, error) {
	entries, err := s.FS.ReadDir(s.at(p))
	if err != nil || filepath.Clean(p) != s.catalog {
		return entries, err
	}
	info, err := s.FS.Lstat(s.entry)
	if err != nil {
		return entries, nil
	}
	entries = slices.DeleteFunc(entries, func(d fs.DirEntry) bool { return d.Name() == s.id })
	entries = append(entries, fs.FileInfoToDirEntry(renamed{info, s.id}))
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

type renamed struct {
	fs.FileInfo
	name string
}

func (r renamed) Name() string { return r.name }
