package extflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// An outside update: staged (`ext stage --for ID`), diffed in the consent, swapped in by `--staged HEX`.

type ConsentDiff struct {
	FromVersion    string       `json:"from_version"`
	FromDigest     string       `json:"from_digest"`
	Manifest       []string     `json:"manifest"`
	Texts          []TextDiff   `json:"texts"`
	Files          []FileChange `json:"files"`
	ServiceNetwork Network      `json:"service_network"`
	// RiskFrom is the installed tree's level when the new one's differs.
	RiskFrom string `json:"risk_from,omitempty"`
	// Contracts: provided contracts the new tree adds, and those it drops.
	Contracts []ContractChange `json:"contracts"`
	Drops     []string         `json:"drops"`
}

// TextDiff, FileChange: Review says why a person cannot review the new file (ext.Unreviewable).
type TextDiff struct {
	Path   string   `json:"path"`
	Kind   string   `json:"kind"`
	Change string   `json:"change"`
	Diff   []string `json:"diff"`
	Review string   `json:"review,omitempty"`
}

type FileChange struct {
	Path     string `json:"path"`
	Change   string `json:"change"`
	OldBytes int64  `json:"old_bytes"`
	NewBytes int64  `json:"new_bytes"`
	Review   string `json:"review,omitempty"`
}

type Network struct {
	Old bool `json:"old"`
	New bool `json:"new"`
}

// diffCells: the most lines of the old file times lines of the new one that a file's diff compares (its table's size).
const diffCells = 4_000_000

// DiffOf: contracts finds the contracts either tree provides, for their risk.
func DiffOf(old *ext.Manifest, oldFiles map[string][]byte, m *ext.Manifest, files map[string][]byte, plan *apply.Plan, contracts ext.ContractLookup) *ConsentDiff {
	d := &ConsentDiff{FromVersion: old.Version, Manifest: []string{}, Texts: []TextDiff{}, Files: []FileChange{}, Drops: []string{},
		Contracts: contractChanges(old, m)}
	if old.Source != nil {
		d.FromDigest = old.Source.Digest
	}
	if diff := apply.UnifiedDiff("a/"+ext.ManifestFile, "b/"+ext.ManifestFile, pretty(oldFiles[ext.ManifestFile]),
		pretty(files[ext.ManifestFile])); diff != nil {
		d.Manifest = diff
	}
	before, after := textsOf(old, oldFiles), textsOf(m, files)
	shown := map[string]bool{ext.ManifestFile: true}
	var paths []string
	for _, t := range append(slices.Clone(after), before...) {
		if !shown[t.Path] {
			shown[t.Path] = true
			paths = append(paths, t.Path)
		}
	}
	for _, p := range paths {
		a, inOld := findText(before, p)
		b, inNew := findText(after, p)
		td := TextDiff{Path: p, Kind: b.Kind, Change: "changed", Review: b.Review}
		from, to := "a/"+p, "b/"+p
		switch {
		case !inOld:
			td.Change, from = "added", "/dev/null"
		case !inNew:
			td.Change, td.Kind, to = "removed", a.Kind, "/dev/null"
		}
		if td.Diff = apply.UnifiedDiff(from, to, lines(a.Text), lines(b.Text)); td.Diff != nil {
			d.Texts = append(d.Texts, td)
		}
	}
	var others []string
	for p := range oldFiles {
		others = append(others, p)
	}
	for p := range files {
		if _, ok := oldFiles[p]; !ok {
			others = append(others, p)
		}
	}
	sort.Strings(others)
	for _, p := range others {
		if shown[p] {
			continue
		}
		a, inOld := oldFiles[p]
		b, inNew := files[p]
		fc := FileChange{Path: p, OldBytes: int64(len(a)), NewBytes: int64(len(b))}
		if inNew && ext.IsText(b) {
			fc.Review = ext.Unreviewable(b)
		}
		switch {
		case !inOld:
			fc.Change = "added"
		case !inNew:
			fc.Change = "removed"
		case !bytes.Equal(a, b):
			fc.Change = "changed"
			// a person approves the code that runs, so what changed in a text file is shown as they can review it
			from, to := lines(string(a)), lines(string(b))
			switch reviewable := ext.IsText(a) && ext.IsText(b) && ext.Unreviewable(a) == "" && fc.Review == ""; {
			case !reviewable:
			case len(from)*len(to) > diffCells:
				fc.Review = "too many lines to compare"
			default:
				if diff := apply.UnifiedDiff("a/"+p, "b/"+p, from, to); diff != nil {
					d.Texts = append(d.Texts, TextDiff{Path: p, Kind: "file", Change: "changed", Diff: diff})
					continue
				}
			}
		default:
			continue
		}
		d.Files = append(d.Files, fc)
	}
	d.ServiceNetwork.Old, d.ServiceNetwork.New = servicesNetwork(old), servicesNetwork(m)
	if from := old.Risk(contracts).Level; from != m.Risk(contracts).Level {
		d.RiskFrom = from
	}
	if plan != nil {
		for _, c := range plan.Extensions {
			if c.ID != m.ID {
				continue
			}
			for _, l := range c.Lines {
				if strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "= kept: ") {
					d.Drops = append(d.Drops, l)
				}
			}
		}
	}
	return d
}

func textsOf(m *ext.Manifest, files map[string][]byte) []ConsentText {
	return ConsentOf(m, files, ConsentSource{}, "", nil, nil).Texts
}

func findText(texts []ConsentText, p string) (ConsentText, bool) {
	for _, t := range texts {
		if t.Path == p {
			return t, true
		}
	}
	return ConsentText{}, false
}

func pretty(data []byte) []string {
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err == nil {
		if out, err := json.MarshalIndent(v, "", "  "); err == nil {
			return lines(string(out))
		}
	}
	return lines(string(data))
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// Updatable: id's manifest when an update may replace its tree (configured outside, or left out of the catalog).
func (v *View) Updatable(id string) (*ext.Manifest, error) {
	m := v.Cat[id]
	if m == nil {
		if m = v.repaired(id); m == nil {
			_, err := v.Known("update", id)
			return nil, err
		}
	}
	switch {
	case m.Origin != ext.OriginOutside:
		return nil, usagef("ext update: %s is one of abox's own extensions. Run abox update to update it with abox", id)
	case v.Config != nil && !v.Config[id]:
		return nil, fmt.Errorf("ext update: %s", v.dropped(id))
	}
	return m, nil
}

// UpdateFrom is where an update without --from reads: the git source again at ref (none: the recorded ref, which a
// branch or tag may have moved). pinned: the recorded ref is a commit and no ref was given, unless a repair. A folder
// or zip was on the admin's machine: --from is needed.
func UpdateFrom(id string, src *ext.Source, ref string, repair bool) (from string, pinned bool, err error) {
	switch {
	case src == nil:
		return "", false, fmt.Errorf("%s has no record of its source. Run %sext update %s --from SOURCE", id, render.BoxHint, id)
	case src.Kind != "git" && ref != "":
		return "", false, usagef("--ref works only for an extension from a git repository, and %s came from a %s. Use --from SOURCE instead", id, kindWord(src.Kind))
	case src.Kind != "git":
		return "", false, fmt.Errorf("%s came from a %s on the admin's machine (%s). Run abox ext update %s --from SOURCE, or abox -b BOX ext update %s --from PATH from a client",
			id, kindWord(src.Kind), src.Location, id, id)
	case ref != "":
		return src.Location + "@" + ref, false, nil
	case commitPattern.MatchString(src.Ref) && !repair:
		return "", true, nil
	case src.Ref != "":
		return src.Location + "@" + src.Ref, false, nil
	}
	return src.Location, false, nil
}

func kindWord(kind string) string {
	if kind == "zip" {
		return "zip"
	}
	return "folder"
}

func StagedHex(hex string) error {
	if !hexPattern.MatchString(hex) {
		return usagef("--staged takes the staged tree's 64 hex digits, not %q", hex)
	}
	return nil
}

func checkStaged(e Env, catalog, id, hex string) (entry string, src *ext.Source, err error) {
	if err := StagedHex(hex); err != nil {
		return "", nil, err
	}
	entry = filepath.Join(catalog, ext.StagedDir, hex)
	if info, err := e.S.FS.Lstat(entry); err != nil || !info.IsDir() {
		return "", nil, fmt.Errorf("no staged tree %s. A staged tree is kept for %s, so stage it again", hex, StagedFor)
	}
	digest := "sha256:" + hex
	treeDir := filepath.Join(entry, ext.OutsideTree)
	files, err := readTree(e.S.FS, treeDir)
	if err != nil {
		return "", nil, err
	}
	if got := ext.DigestFiles(files); got != digest {
		return "", nil, fmt.Errorf("the staged tree %s changed after it was staged and is now %s, so nothing was changed", hex, got)
	}
	data, err := e.S.FS.ReadFile(filepath.Join(entry, ext.SourceFile))
	if err != nil {
		return "", nil, fmt.Errorf("the staged tree %s has no %s. Stage it again", hex, ext.SourceFile)
	}
	if src, err = ext.ParseSource(data); err != nil || src.Digest != digest {
		return "", nil, fmt.Errorf("the staged tree %s is not approved by its %s. Stage it again", hex, ext.SourceFile)
	}
	m, _ := ext.LoadOutside(ext.FilesReader(treeDir, files), treeDir, nil)
	if m == nil || m.ID != id {
		got := "no extension"
		if m != nil {
			got = "the extension " + m.ID
		}
		return "", nil, fmt.Errorf("the staged tree %s is %s, not %s, so nothing was changed", hex, got, id)
	}
	src.AddedAt, src.AddedBy = e.now().UTC().Format(time.RFC3339), e.Actor
	return entry, src, nil
}

// SwapStaged moves the installed entry aside; undo puts both back, done keeps the old as id's previous tree (keepPrev).
// Lock held by caller.
func SwapStaged(e Env, p box.Paths, id, hex string) (src *ext.Source, undo, done func() error, err error) {
	catalog := box.OutsideCatalog(p)
	entry, src, err := checkStaged(e, catalog, id, hex)
	if err != nil {
		return nil, nil, nil, err
	}
	dest := filepath.Join(catalog, id)
	if info, err := e.S.FS.Lstat(dest); err != nil || !info.IsDir() {
		return nil, nil, nil, fmt.Errorf("the outside catalog has no %s to update. Run %sext add --from SOURCE to add it", id, render.BoxHint)
	}
	if err := writeSource(e.S.FS, filepath.Join(entry, ext.SourceFile), src); err != nil {
		return nil, nil, nil, err
	}
	aside, err := e.S.FS.MkdirTemp(filepath.Join(catalog, ext.StagedDir), ".prev-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("could not keep the installed tree aside: %w", err)
	}
	old := filepath.Join(aside, id)
	if err := e.S.FS.Rename(dest, old); err != nil {
		_ = e.S.FS.RemoveAll(aside)
		return nil, nil, nil, fmt.Errorf("could not move the installed tree aside: %w", err)
	}
	if err := e.S.FS.Rename(entry, dest); err != nil {
		if berr := e.S.FS.Rename(old, dest); berr != nil {
			return nil, nil, nil, fmt.Errorf("could not move the staged tree into the catalog: %w. The installed tree could not go back either, and it is in %s: %v", err, old, berr)
		}
		_ = e.S.FS.RemoveAll(aside)
		return nil, nil, nil, fmt.Errorf("could not move the staged tree into the catalog: %w", err)
	}
	undo = func() error {
		if err := e.S.FS.Rename(dest, entry); err != nil {
			return err
		}
		if err := e.S.FS.Rename(old, dest); err != nil {
			return fmt.Errorf("the installed tree is in %s: %w", old, err)
		}
		return e.S.FS.RemoveAll(aside)
	}
	done = func() error {
		err := keepPrev(e, catalog, id, old)
		if rerr := e.S.FS.RemoveAll(aside); err == nil {
			err = rerr
		}
		return err
	}
	return src, undo, done, nil
}

func (v *View) OutsideTree(id string) string {
	catalog := box.OutsideCatalog(v.P)
	if catalog == "" || v.fs == nil || !ext.IsID(id) {
		return ""
	}
	dir := filepath.Join(catalog, id)
	if info, err := v.fs.Lstat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// DropTree deletes id's unheld outside tree, rechecked under the apply lock; dir "" when none deleted.
func DropTree(ctx context.Context, e Env, id string) (dir string, err error) {
	v, err := Load(ctx, e)
	if err != nil {
		return "", err
	}
	if dir = v.OutsideTree(id); dir == "" || v.Holds(id) {
		return "", nil
	}
	lock, err := sys.AcquireApplyLock(ctx, v.P.Etc, e.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return "", err
	}
	defer lock.Release()
	if held, err := StillGone(ctx, e, id); err != nil || held {
		return "", err
	}
	if err := e.S.FS.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("could not delete %s: %w", dir, err)
	}
	return dir, nil
}

// contractChanges: what an update adds to or takes from the provided contracts.
func contractChanges(old, m *ext.Manifest) []ContractChange {
	out := []ContractChange{}
	was, now := slices.Sorted(maps.Keys(old.Provides)), slices.Sorted(maps.Keys(m.Provides))
	for _, k := range now {
		if !slices.Contains(was, k) {
			out = append(out, ContractChange{Change: "added", Kind: "provides", Contract: k})
		}
	}
	for _, k := range was {
		if !slices.Contains(now, k) {
			out = append(out, ContractChange{Change: "removed", Kind: "provides", Contract: k})
		}
	}
	return out
}

type ContractChange struct {
	Change   string `json:"change"`
	Kind     string `json:"kind"`
	Contract string `json:"contract"`
}
