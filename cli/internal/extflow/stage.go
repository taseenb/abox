package extflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Staging: the box reads and checks an outside tree, keeps it in .staged/<digest-hex>/ of the outside catalog and
// answers the consent material; on the admin's yes only that tree moves into the catalog.

const StagedFor = time.Hour

// StageRequest: From is a folder, zip or public git URL on the box, or "-" for the gzip tar on In; Path is a git
// source's folder; Via is the face that adds, recorded in source.json.
type StageRequest struct {
	From string
	Path string
	Sent *ext.Source
	In   io.Reader
	For  string
	Set  []string
	// Options: the option values a face sends (the web's), Set's KEY=VALUE applied over them.
	Options *box.Object
	Via     string
	Back    bool // For's previous tree (ext.PrevTree) staged again, From and Path unused
}

func Stage(ctx context.Context, e Env, req StageRequest) (*Consent, error) {
	v, err := Load(ctx, e)
	if err != nil {
		return nil, err
	}
	catalog := box.OutsideCatalog(v.P)
	if catalog == "" {
		return nil, errors.New("this box has no state directory for its outside catalog")
	}
	staged := filepath.Join(catalog, ext.StagedDir)
	for _, dir := range []string{catalog, staged} {
		if err := e.S.FS.EnsureDir(dir, box.OutsideCatalogMode); err != nil {
			return nil, fmt.Errorf("could not make %s: %w", dir, err)
		}
	}
	pruneStaged(e, staged)
	var tree exttree.Tree
	var src ConsentSource
	if req.From == "-" {
		if req.Sent == nil {
			return Refused("--from - needs --source-json, the client's description of what it sent"), nil
		}
		if problem := checkSent(req.Sent); problem != "" {
			return Refused("--source-json: " + problem), nil
		}
		if tree, err = exttree.FromTar(req.In); err != nil {
			return Refused(err.Error()), nil
		}
		src = ConsentSource{Kind: req.Sent.Kind, Location: req.Sent.Location, Ref: req.Sent.Ref, Commit: req.Sent.Commit, Path: req.Sent.Path}
		if req.Sent.Digest != tree.Digest {
			return Refused(fmt.Sprintf("the box read the tree %s, but the client read %s, so nothing was staged", tree.Digest, req.Sent.Digest)), nil
		}
	} else if tree, src, err = readFrom(ctx, e, req, catalog, staged); err != nil {
		return Refused(err.Error()), nil
	}
	hex := strings.TrimPrefix(tree.Digest, "sha256:")
	entry := filepath.Join(staged, hex)
	treeDir := filepath.Join(entry, ext.OutsideTree)
	m, problems := ext.LoadOutside(ext.FilesReader(treeDir, tree.Files), treeDir, ownIDs(v.Cat))
	if problems != nil {
		return Refused(problems...), nil
	}
	opts, problem := optionsOf(m, req.Options, req.Set)
	if problem != "" {
		return Refused(problem), nil
	}
	source := &ext.Source{V: 1, Kind: src.Kind, Location: src.Location, Ref: src.Ref, Commit: src.Commit, Path: src.Path, Digest: tree.Digest,
		Files: len(tree.Files), Bytes: tree.Bytes, AddedAt: e.now().UTC().Format(time.RFC3339), AddedBy: e.Actor, Via: "cli"}
	if req.Via != "" {
		if !slices.Contains(ext.SourceVias, req.Via) {
			return nil, fmt.Errorf("a stage via %q: not one of %s", req.Via, strings.Join(ext.SourceVias, ", "))
		}
		source.Via = req.Via
	}
	if problems := v.admits(e, catalog, m, source, req.For); problems != nil {
		return Refused(problems...), nil
	}
	old := v.Cat[req.For]
	// the installed tree again is nothing to update, unless an option is set
	if old != nil && old.Source != nil && old.Source.Digest == tree.Digest && len(req.Set) == 0 && req.Options == nil {
		return &Consent{OK: true, Unchanged: true, ID: m.ID, Version: m.Version, Name: m.Name, Source: &src, Digest: tree.Digest,
			Files: len(tree.Files), Bytes: tree.Bytes}, nil
	}
	if err := writeStaged(e, staged, entry, tree, m, source); err != nil {
		return nil, err
	}
	plan, err := planWith(ctx, e, v, m, catalog, entry, opts)
	if err != nil {
		return nil, err
	}
	contracts := v.Contracts()
	c := ConsentOf(m, tree.Files, src, tree.Digest, plan, contracts)
	c.Warnings = append(slices.Clone(m.Warnings), HostWarnings(e.S.FS, v.P, m)...)
	c.Options = ToFill(m, opts)
	if old != nil {
		oldFiles, err := readTree(e.S.FS, old.Dir)
		if err != nil {
			return nil, err
		}
		c.Diff = DiffOf(old, oldFiles, m, tree.Files, plan, contracts)
	} else if o := v.keptOutEntry(req.For); req.For != "" && o != nil && o.Manifest != nil {
		oldFiles, err := readTree(e.S.FS, o.Manifest.Dir)
		if err != nil {
			return nil, err
		}
		c.Diff = DiffOf(o.Manifest, oldFiles, m, tree.Files, plan, contracts)
		c.Diff.FromDigest = ext.DigestFiles(oldFiles)
	}
	return c, nil
}

func ownIDs(cat ext.Catalog) []string {
	var own []string
	for _, id := range cat.IDs() {
		if cat[id].Origin == ext.OriginAbox {
			own = append(own, id)
		}
	}
	return own
}

// admits: why m may not join the catalog (id taken, an unowned system folder, a merged-catalog refusal).
func (v *View) admits(e Env, catalog string, m *ext.Manifest, src *ext.Source, forID string) []string {
	old := v.Cat[m.ID]
	switch {
	case forID != "" && forID != m.ID:
		return []string{fmt.Sprintf("the tree is the extension %s, not %s", m.ID, forID)}
	case forID != "" && old == nil && !v.Repairs(forID):
		return []string{fmt.Sprintf("%s is not in the catalog. Run %sext add --from SOURCE to add it", forID, render.BoxHint)}
	case old != nil && old.Origin != ext.OriginOutside:
		return []string{fmt.Sprintf("%s is one of abox's own extensions, and it comes with abox", m.ID)}
	case forID != "" && v.Config != nil && !v.Config[forID]:
		return []string{v.dropped(forID)}
	case forID == "" && old != nil:
		return []string{fmt.Sprintf("%s is already in the outside catalog. Run %sext update %s --from SOURCE to replace its tree", m.ID, render.BoxHint, m.ID)}
	}
	if _, err := e.S.FS.Lstat(filepath.Join(catalog, m.ID)); err == nil && forID == "" {
		return []string{fmt.Sprintf("the outside catalog holds a folder %[1]s that does not load. Run %[2]sext list to see why. Run %[2]sext update %[1]s --from SOURCE to replace it with an approved tree, or %[2]sext remove %[1]s to delete it", m.ID, render.BoxHint)}
	}
	installed, recorded := v.State[m.ID]
	keptRecord, kept := v.Kept[m.ID]
	var problems []string
	// its data, and its hooks' /run/<id> and units' *Directory= names: a record owns the ones it made
	var keptData []string
	if data, err := e.S.FS.ReadFile(v.P.Retained); err == nil {
		if r, err := box.ReadRetained(data); err == nil {
			keptData = r.ExtensionData
		}
	}
	folders := ext.PresentFolders(e.S.FS.Lstat, v.P.Root, m.ID)
	var rec *ext.Installed
	switch {
	case recorded:
		rec = &installed
	case kept:
		rec = &keptRecord
	}
	unitText := func(u string) string {
		data, _ := e.S.FS.ReadFile(filepath.Join(v.P.Systemd, u))
		return string(data)
	}
	ownFolders := ext.FoldersOwned(m.ID, rec, folders, unitText)
	for _, dir := range folders {
		switch {
		case slices.Contains(ownFolders, dir):
		case rec != nil:
			problems = append(problems, ext.FolderProblems(m.ID, []string{dir}, ownFolders)...)
		case slices.ContainsFunc(keptData, func(kept string) bool { return kept == v.P.Root+dir || strings.HasPrefix(kept, v.P.Root+dir+"/") }):
			problems = append(problems, fmt.Sprintf("%s holds data that an uninstall kept, and a new install cannot reuse them. %s lists them. To delete them, run sudo rm -rf %s", dir, v.P.Retained, v.P.Root+dir))
		default:
			problems = append(problems, fmt.Sprintf("%s exists and does not belong to this extension. An outside extension's id must not name a folder the system already has, so choose another id", dir))
		}
	}
	present := ext.NamespaceAccounts(e.S.FS.ReadFile, v.P.Root, m.ID)
	var own []string
	switch {
	case recorded:
		own = ext.AccountsOwned(&installed, nil)
	case kept:
		own = ext.AccountsOwned(nil, &keptRecord)
	}
	problems = append(problems, ext.AccountProblems(m.ID, present, own)...)
	problems = append(problems, v.takes(e, m, rec)...)
	if problems != nil {
		return problems
	}
	cat := maps.Clone(v.Cat)
	delete(cat, forID)
	return cat.Admit([]ext.OutsideEntry{{ID: m.ID, Source: src, Manifest: m}})[0].Problems
}

func writeStaged(e Env, staged, entry string, tree exttree.Tree, m *ext.Manifest, src *ext.Source) error {
	tmp, err := e.S.FS.MkdirTemp(staged, ".new-*")
	if err != nil {
		return fmt.Errorf("could not stage the tree: %w", err)
	}
	done := false
	defer func() {
		if !done {
			_ = e.S.FS.RemoveAll(tmp)
		}
	}()
	if err := exttree.Write(e.S.FS, filepath.Join(tmp, ext.OutsideTree), tree, m.Executables()); err != nil {
		return fmt.Errorf("could not stage the tree: %w", err)
	}
	if err := writeSource(e.S.FS, filepath.Join(tmp, ext.SourceFile), src); err != nil {
		return err
	}
	if err := e.S.FS.RemoveAll(entry); err != nil {
		return fmt.Errorf("could not replace %s: %w", entry, err)
	}
	if err := e.S.FS.Rename(tmp, entry); err != nil {
		return fmt.Errorf("could not stage the tree: %w", err)
	}
	done = true
	return nil
}

func writeSource(fsys sys.FS, file string, src *ext.Source) error {
	data, err := json.MarshalIndent(src, "", "  ")
	if err != nil {
		return err
	}
	if err := fsys.WriteFile(file, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("could not write %s: %w", file, err)
	}
	return nil
}

func pruneStaged(e Env, staged string) {
	entries, err := e.S.FS.ReadDir(staged)
	if err != nil {
		return
	}
	for _, d := range entries {
		if info, err := d.Info(); err == nil && d.Name() != ext.PrevDir && e.now().Sub(info.ModTime()) > StagedFor {
			_ = e.S.FS.RemoveAll(filepath.Join(staged, d.Name()))
		}
	}
}

// takeStaged: the tree must still digest to hex, approved by source.json, its manifest id's. Lock held by caller.
func takeStaged(e Env, p box.Paths, id, hex string) (src *ext.Source, undo func() error, err error) {
	catalog := box.OutsideCatalog(p)
	entry, src, err := checkStaged(e, catalog, id, hex)
	if err != nil {
		return nil, nil, err
	}
	dest := filepath.Join(catalog, id)
	if _, err := e.S.FS.Lstat(dest); err == nil {
		return nil, nil, fmt.Errorf("the outside catalog already has %s, so nothing was added", id)
	}
	if err := writeSource(e.S.FS, filepath.Join(entry, ext.SourceFile), src); err != nil {
		return nil, nil, err
	}
	if err := e.S.FS.Rename(entry, dest); err != nil {
		return nil, nil, fmt.Errorf("could not move the staged tree into the catalog: %w", err)
	}
	return src, func() error { return e.S.FS.Rename(dest, entry) }, nil
}

func readTree(fsys sys.FS, dir string) (map[string][]byte, error) {
	entries, err := fsys.ReadTree(dir, sys.TreeLimits{Entries: exttree.MaxEntries, Bytes: exttree.MaxBytes})
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	files := map[string][]byte{}
	for _, x := range entries {
		switch {
		case x.Mode.IsDir():
		case x.Mode.IsRegular() && x.Link == "":
			files[x.Name] = x.Data
		default:
			return nil, fmt.Errorf("%s: %s is not a plain file", dir, x.Name)
		}
	}
	return files, nil
}

func TreeFiles(fsys sys.FS, m *ext.Manifest) (map[string][]byte, error) { return readTree(fsys, m.Dir) }

type Installed struct {
	View     *View
	Manifest *ext.Manifest
	Source   *ext.Source
	undo     func() error
}

// InstallStaged moves the tree in as id and reloads: id must load, else it goes back. Lock held; PutBack undoes.
func InstallStaged(ctx context.Context, e Env, id, hex string) (*Installed, error) {
	v, err := Load(ctx, e)
	if err != nil {
		return nil, err
	}
	src, undo, err := takeStaged(e, v.P, id, hex)
	if err != nil {
		return nil, err
	}
	in := &Installed{Source: src, undo: undo}
	if v, err = Load(ctx, e); err != nil {
		return nil, in.PutBack(err)
	}
	if in.View, in.Manifest = v, v.Cat[id]; in.Manifest == nil {
		err := v.KeptOut(id)
		if err == nil {
			err = fmt.Errorf("the outside catalog cannot load %s, so nothing was added", id)
		}
		return nil, in.PutBack(err)
	}
	return in, nil
}

func (in *Installed) PutBack(err error) error {
	uerr := in.undo()
	switch {
	case uerr == nil:
		return err
	case err == nil:
		return fmt.Errorf("the tree could not go back to the staged trees: %w", uerr)
	}
	return fmt.Errorf("%w. The tree could not go back to the staged trees either: %v", err, uerr)
}
