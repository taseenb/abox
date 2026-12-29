package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
)

// planPiece plans with the tree as it would be after the change. The digest covers the plan, the admin's file and the
// piece's files.
func planPiece(ctx context.Context, d Deps, t *adminfiles.Tree, c pieceChange, plugins bool) (*apply.Plan, string, error) {
	a := t.Admin
	entries, problems, err := readTree(t)
	if err != nil {
		return nil, "", &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	if problems != nil {
		return nil, "", Refused("%s", strings.Join(problems, "; "))
	}
	dir, err := d.S.FS.MkdirTemp(d.S.Getenv("TMPDIR"), "abox-admin-plan-*")
	if err != nil {
		return nil, "", fmt.Errorf("could not make a temporary directory: %w", err)
	}
	defer func() { _ = d.S.FS.RemoveAll(dir) }()
	staged := filepath.Join(dir, filepath.Base(t.Source))
	if err := d.S.FS.EnsureDir(staged, 0o755); err != nil {
		return nil, "", err
	}
	state := &bytes.Buffer{}
	for _, e := range entries {
		removed := false
		for _, r := range c.remove {
			removed = removed || under(e.Path, r)
		}
		for _, t := range c.touches() {
			if under(e.Path, t) {
				fmt.Fprintf(state, "%d:%s:%d:%d:", len(e.Path), e.Path, e.Kind, len(e.Data))
				state.Write(e.Data)
			}
		}
		if removed || (c.text != nil && e.Path == c.rel && e.Kind == box.EntryFile) {
			continue
		}
		to := filepath.Join(staged, filepath.FromSlash(e.Path))
		switch e.Kind {
		case box.EntryDir:
			err = d.S.FS.EnsureDir(to, 0o755)
		case box.EntryFile:
			err = d.S.FS.WriteFile(to, e.Data, 0o644)
		default:
			return nil, "", Refused("%s: only plain files and directories are allowed. A link, a device or a second name of a file is "+
				"refused. Fix it in a terminal", treeAbs(t, e.Path))
		}
		if err != nil {
			return nil, "", fmt.Errorf("could not stage %s: %w", e.Path, err)
		}
	}
	if c.text != nil {
		to := filepath.Join(staged, filepath.FromSlash(c.rel))
		if err := ensureDirs(d, staged, filepath.Dir(to)); err != nil {
			return nil, "", err
		}
		if err := d.S.FS.WriteFile(to, c.text, 0o644); err != nil {
			return nil, "", fmt.Errorf("could not stage %s: %w", c.rel, err)
		}
	}
	b, _, err := planBox(ctx, d)
	if err != nil {
		return nil, "", err
	}
	b.AdminSource = staged
	current, err := readAdminFile(d, a)
	if err != nil {
		return nil, "", err
	}
	p, err := planStaged(d, b, a, current)
	if err != nil {
		return nil, "", err
	}
	named(p, staged, t.Source)
	if plugins && p.Valid && c.text != nil && strings.HasSuffix(c.rel, ".js") {
		if words := checkPlugin(b, t, c); words != "" {
			p.Valid = false
			p.Problems = append(p.Problems, box.Problem{Path: treeAbs(t, c.rel), Message: words})
		}
	}
	digest := digestOf([]byte(changeDigest(p, current) + ":" + digestOf(state.Bytes())))
	return p, digest, nil
}

func ensureDirs(d Deps, root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return err
	}
	at := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		if err := d.S.FS.EnsureDir(at, 0o755); err != nil {
			return fmt.Errorf("could not stage %s: %w", at, err)
		}
	}
	return nil
}

func named(p *apply.Plan, staged, source string) {
	if p.Admin != nil {
		p.Admin.Source = source
	}
	for i := range p.Problems {
		p.Problems[i].Path = strings.ReplaceAll(p.Problems[i].Path, staged, source)
		p.Problems[i].Message = strings.ReplaceAll(p.Problems[i].Message, staged, source)
	}
}

// readTree: the admin's tree as it stands (no entry when it is not there), or why it cannot be one.
func readTree(t *adminfiles.Tree) ([]box.TreeEntry, []string, error) {
	set, problems, err := t.AB.ReadAdmin(t.Source)
	if err != nil || problems != nil {
		return nil, problems, err
	}
	return set.Entries, nil, nil
}

func checkPlugin(b *apply.Box, t *adminfiles.Tree, c pieceChange) string {
	q := b.Clone()
	var said bytes.Buffer
	q.S.Err = &said
	q.AdminSource = t.Source
	if err := q.CheckScripts([]box.TreeEntry{{Path: c.rel, Kind: box.EntryFile, Data: c.text}}); err != nil {
		words := strings.TrimSpace(strings.TrimPrefix(said.String(), treeAbs(t, c.rel)+": "))
		if words == "" {
			words = err.Error()
		}
		return words
	}
	return ""
}

func applyPiece(ctx context.Context, d Deps, t *adminfiles.Tree, digest string, c pieceChange) (*ConfigApplied, error) {
	a := t.Admin
	via := ""
	if d.Actor.Via == ViaWeb {
		via = "web"
	}
	f := &adminfiles.Flow{Env: d.env(), Admin: a}
	held, err := f.Hold(ctx, t.LockID(c.kind, c.name), treeAbs(t, c.rel), adminfiles.Holder{User: a.User, Via: via})
	var busy *adminfiles.BusyError
	if errors.As(err, &busy) {
		return nil, Conflict("%s", busy.Words)
	}
	if err != nil {
		return nil, err
	}
	defer held.Release()
	lock, err := sys.AcquireApplyLock(ctx, d.P.Etc, d.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return nil, Conflict("%v", err)
	}
	defer lock.Release()
	p, now, err := planPiece(ctx, d, t, c, false)
	if err != nil {
		return nil, err
	}
	if !p.Valid {
		return nil, Refused("the configuration is not valid: %s", problemWords(p.Problems))
	}
	if now != digest {
		return nil, stalePlan(p, now)
	}
	undo, err := changePiece(d, held, t, c)
	if err != nil {
		undo()
		return nil, err
	}
	b, _, err := planBox(ctx, d)
	if err != nil {
		undo()
		return nil, err
	}
	b.AdminSource = t.Source
	b.Expect = p.Digest
	run := d.Apply
	if run == nil {
		run = engine.ApplyLocked
	}
	res := &ConfigApplied{Plan: p, Restarted: []string{}}
	err = run(ctx, b, a.File)
	res.Restarted = append(res.Restarted, b.Restarted...)
	res.Reloaded = b.Reloaded
	res.DeployedBackup = b.Backup
	res.ExtensionsFailed = apply.FailedIDs(err)
	if err != nil {
		if !b.Started {
			undo()
			if errors.Is(err, apply.ErrStale) {
				return nil, Conflict("%v", err)
			}
		}
		return res, &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
	}
	res.Applied = true
	return res, nil
}

func changePiece(d Deps, held *adminfiles.Held, t *adminfiles.Tree, c pieceChange) (func(), error) {
	type kept struct {
		rel  string
		data []byte
	}
	var before []kept
	entries, _, err := readTree(t)
	if err != nil {
		return func() {}, err
	}
	for _, e := range entries {
		for _, t := range c.touches() {
			if under(e.Path, t) && e.Kind == box.EntryFile {
				before = append(before, kept{rel: e.Path, data: e.Data})
			}
		}
	}
	// the topmost directory the write makes (the source itself, a skill's directory), removed by the undo
	made := ""
	if c.text != nil {
		for at := filepath.Dir(treeAbs(t, c.rel)); ; at = filepath.Dir(at) {
			if !treeHas(d, at) {
				made = at
			}
			if at == t.Source || len(at) <= len(t.Source) {
				break
			}
		}
	}
	undo := func() {
		if made != "" {
			_ = held.RemoveAll(made)
		}
		if c.text != nil && made == "" {
			_ = held.Remove(treeAbs(t, c.rel))
		}
		for _, k := range before {
			_ = held.Write(treeAbs(t, k.rel), k.data, 0o644)
		}
	}
	if c.text != nil {
		return undo, held.Write(treeAbs(t, c.rel), c.text, 0o644)
	}
	for _, rel := range c.remove {
		if err := held.RemoveAll(treeAbs(t, rel)); err != nil {
			return undo, fmt.Errorf("could not remove %s: %w", treeAbs(t, rel), err)
		}
	}
	return undo, nil
}
