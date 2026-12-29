package extflow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The previous tree: the catalog entry an update (or `ext update ID --back`) replaced, kept in ext.PrevTree until that
// extension's next settled apply (the engine drops it) or its removal; the next update replaces it.

// Prev: id's previous tree, its version and when the update replaced it (RFC 3339).
type Prev struct {
	Version string `json:"version"`
	KeptAt  string `json:"kept_at,omitempty"`
}

// Date: the day the update replaced it.
func (p *Prev) Date() string {
	if t, err := time.Parse(time.RFC3339, p.KeptAt); err == nil {
		return t.UTC().Format(time.DateOnly)
	}
	return "an unknown day"
}

// Back: the plan's words of a --back.
func (p *Prev) Back() string {
	return fmt.Sprintf("back to %s (the tree kept from before the update of %s)", p.Version, p.Date())
}

// KeptPrev: id's previous tree, nil when none is kept or it cannot be read.
func KeptPrev(fsys sys.FS, catalog, id string) *Prev {
	if catalog == "" || !ext.IsID(id) {
		return nil
	}
	_, _, m, err := readPrev(fsys, catalog, id)
	if err != nil {
		return nil
	}
	p := &Prev{Version: m.Version}
	if data, err := fsys.ReadFile(ext.PrevTree(catalog, id) + ".kept"); err == nil {
		p.KeptAt = strings.TrimSpace(string(data))
	}
	return p
}

var errNoPrev = errors.New("no previous tree is kept")

// readPrev reads id's previous tree as a staged one: its files, the source it was approved from, its manifest.
func readPrev(fsys sys.FS, catalog, id string) (exttree.Tree, ConsentSource, *ext.Manifest, error) {
	dir := ext.PrevTree(catalog, id)
	if info, err := fsys.Lstat(dir); err != nil || !info.IsDir() {
		return exttree.Tree{}, ConsentSource{}, nil, errNoPrev
	}
	treeDir := filepath.Join(dir, ext.OutsideTree)
	files, err := readTree(fsys, treeDir)
	if err != nil {
		return exttree.Tree{}, ConsentSource{}, nil, err
	}
	data, err := fsys.ReadFile(filepath.Join(dir, ext.SourceFile))
	if err != nil {
		return exttree.Tree{}, ConsentSource{}, nil, fmt.Errorf("the previous tree of %s has no %s", id, ext.SourceFile)
	}
	src, err := ext.ParseSource(data)
	digest := ext.DigestFiles(files)
	if err != nil || src.Digest != digest {
		return exttree.Tree{}, ConsentSource{}, nil, fmt.Errorf("the previous tree of %s changed after it was kept, so it is not approved", id)
	}
	m, _ := ext.LoadOutside(ext.FilesReader(treeDir, files), treeDir, nil)
	if m == nil || m.ID != id {
		return exttree.Tree{}, ConsentSource{}, nil, fmt.Errorf("the previous tree of %s is not that extension", id)
	}
	var bytes int64
	for _, b := range files {
		bytes += int64(len(b))
	}
	return exttree.Tree{Files: files, Digest: digest, Bytes: bytes},
		ConsentSource{Kind: src.Kind, Location: src.Location, Ref: src.Ref, Commit: src.Commit, Path: src.Path}, m, nil
}

// readFrom reads the tree a stage names: req.For's previous tree (--back), or req.From.
func readFrom(ctx context.Context, e Env, req StageRequest, catalog, staged string) (exttree.Tree, ConsentSource, error) {
	if !req.Back {
		return ReadSource(ctx, e.S, req.From, req.Path, staged)
	}
	tree, src, _, err := readPrev(e.S.FS, catalog, req.For)
	return tree, src, err
}

// keepPrev keeps old (id's catalog entry an update replaced) as its previous tree, in place of the one kept before.
func keepPrev(e Env, catalog, id, old string) error {
	dir := ext.PrevTree(catalog, id)
	if err := e.S.FS.EnsureDir(filepath.Dir(dir), box.OutsideCatalogMode); err != nil {
		return err
	}
	if err := DropPrev(e.S.FS, catalog, id); err != nil {
		return err
	}
	if err := e.S.FS.Rename(old, dir); err != nil {
		return err
	}
	return e.S.FS.WriteFile(dir+".kept", []byte(e.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// DropPrev deletes id's previous tree, if one is kept.
func DropPrev(fsys sys.FS, catalog, id string) error {
	dir := ext.PrevTree(catalog, id)
	if err := fsys.RemoveAll(dir); err != nil {
		return err
	}
	return fsys.RemoveAll(dir + ".kept")
}
