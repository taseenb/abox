package adminfiles

// The prompt overrides: states against abox's defaults, backed-up writes under the lock, plan then apply.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	StateDefault = box.PromptStateDefault
	StateYours   = box.PromptStateYours
	StateChanged = box.PromptStateChanged
	StateUnknown = box.PromptStateUnknown
)

const BackupsKept = 10

const stampLayout = "20060102T150405.000Z"

type PromptsWhere struct {
	P        box.Paths
	Admin    sys.Admin
	Source   string
	Deployed string
	Tree     string
	Env      *flow.Env
	// Test seams: nil means ApplyBox and engine.ApplyLocked.
	NewBox func(ctx context.Context) (*apply.Box, string, error)
	Run    func(ctx context.Context, b *apply.Box, source string) error
}

func LocatePrompts(ctx context.Context, e *flow.Env) (*PromptsWhere, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	a, err := e.Admin(ctx, p)
	if err != nil {
		return nil, err
	}
	return &PromptsWhere{P: p, Admin: a, Source: apply.PromptsSourceOf(a.Home), Deployed: apply.PromptsDeployed(p), Tree: p.Tree, Env: e}, nil
}

func BackupDir(home string) string { return filepath.Join(home, ".abox", "backups", "prompts") }

func PromptLockID(name string) string { return "prompts-" + strings.ReplaceAll(name, "/", "-") }

func prompt(name string) (box.Prompt, error) {
	if p, ok := box.PromptByName(name); ok {
		return p, nil
	}
	names := make([]string, 0, len(box.Prompts))
	for _, p := range box.Prompts {
		names = append(names, p.Name)
	}
	return box.Prompt{}, fmt.Errorf("%q is not a prompt. The prompts are %s", name, strings.Join(names, ", "))
}

func (w *PromptsWhere) Defaults() (map[string][]byte, error) {
	return apply.PromptDefaults(w.Env.FS, w.Tree)
}

type Folder struct {
	Set      *box.PromptSet
	Problems []string
	Warnings []string
}

func (w *PromptsWhere) read(dir string, defaults map[string][]byte) (*Folder, error) {
	set, problems, warnings, err := apply.ReadPrompts(w.Env.FS, dir, defaults)
	if err != nil {
		return nil, err
	}
	return &Folder{Set: set, Problems: problems, Warnings: warnings}, nil
}

// Anything that is not a plain file or a folder is a problem, never read.
func (w *PromptsWhere) files(dir string) (map[string][]byte, []string, error) {
	entries, problems, err := apply.ReadPromptEntries(w.Env.FS, dir)
	if err != nil || problems != nil {
		return nil, problems, err
	}
	out := map[string][]byte{}
	for _, e := range entries {
		switch e.Kind {
		case box.EntryFile:
			out[e.Path] = e.Data
		case box.EntryOther:
			problems = append(problems, path.Join(dir, e.Path)+": only plain files and directories are allowed. A link, a device or a second name of a file is refused")
		}
	}
	return out, problems, nil
}

type Item struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	State       string `json:"state"`
	Applied     bool   `json:"applied"`
}

type ListPrompts struct {
	Source   string   `json:"source"`
	Deployed string   `json:"deployed"`
	Prompts  []Item   `json:"prompts"`
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
}

func (w *PromptsWhere) List() (*ListPrompts, error) {
	defaults, err := w.Defaults()
	if err != nil {
		return nil, err
	}
	out := &ListPrompts{Source: w.Source, Deployed: w.Deployed, Prompts: []Item{}, Problems: []string{}, Warnings: []string{}}
	src, problems, err := w.files(w.Source)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		out.Problems = problems
	} else if f, err := w.read(w.Source, defaults); err != nil {
		return nil, err
	} else {
		if f.Problems != nil {
			out.Problems = f.Problems
		}
		if f.Warnings != nil {
			out.Warnings = f.Warnings
		}
	}
	dep, _, err := w.files(w.Deployed)
	if err != nil {
		return nil, err
	}
	for _, p := range box.Prompts {
		rel, base := p.Name+".md", "base/"+p.Name+".md"
		_, has := src[rel]
		b, hasBase := src[base]
		out.Prompts = append(out.Prompts, Item{Name: p.Name, Kind: p.Kind, Description: p.Description,
			State:   State(has, hasBase, b, defaults[p.Name]),
			Applied: sameFile(src, dep, rel) && sameFile(src, dep, base)})
	}
	return out, nil
}

func State(has, hasBase bool, base, def []byte) string {
	return box.PromptState(has, hasBase, base, def)
}

func sameFile(a, b map[string][]byte, rel string) bool {
	x, inA := a[rel]
	y, inB := b[rel]
	return inA == inB && bytes.Equal(x, y)
}

type Texts struct {
	Prompt   box.Prompt
	Override []byte
	Base     []byte
	Default  []byte
}

func (t *Texts) InForce() []byte {
	if t.Override != nil {
		return t.Override
	}
	return t.Default
}

func (w *PromptsWhere) Texts(name string) (*Texts, error) {
	p, err := prompt(name)
	if err != nil {
		return nil, err
	}
	defaults, err := w.Defaults()
	if err != nil {
		return nil, err
	}
	src, problems, err := w.files(w.Source)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return &Texts{Prompt: p, Override: src[p.Name+".md"], Base: src["base/"+p.Name+".md"], Default: defaults[p.Name]}, nil
}

func (w *PromptsWhere) Hold(ctx context.Context, name string, holder Holder) (*Held, error) {
	if _, err := prompt(name); err != nil {
		return nil, err
	}
	f := &Flow{Env: w.Env, Admin: w.Admin}
	return f.Hold(ctx, PromptLockID(name), w.path(name), holder)
}

func (w *PromptsWhere) path(name string) string {
	return filepath.Join(w.Source, filepath.FromSlash(name)+".md")
}

func (w *PromptsWhere) basePath(name string) string {
	return filepath.Join(w.Source, "base", filepath.FromSlash(name)+".md")
}

type Change struct {
	Name     string
	Override []byte
	Base     []byte
}

// Change writes as the admin (files 0600, folders 0700) after a backup and returns the undo. The caller holds the lock.
func (w *PromptsWhere) Change(h *Held, c Change) (undo func(), err error) {
	if _, err := prompt(c.Name); err != nil {
		return func() {}, err
	}
	t, err := w.Texts(c.Name)
	if err != nil {
		return func() {}, err
	}
	stamp := ""
	if t.Override != nil {
		if stamp, err = w.backup(h, c.Name, t.Override, t.Base); err != nil {
			return func() {}, err
		}
	}
	undo = func() {
		w.put(h, w.path(c.Name), t.Override)
		w.put(h, w.basePath(c.Name), t.Base)
		if stamp != "" {
			w.dropBackup(h, c.Name, stamp)
		}
	}
	if err := w.set(h, w.path(c.Name), c.Override); err != nil {
		return undo, err
	}
	return undo, w.set(h, w.basePath(c.Name), c.Base)
}

func (w *PromptsWhere) set(h *Held, path string, data []byte) error {
	if data == nil {
		if err := h.Remove(path); err != nil {
			return fmt.Errorf("could not remove %s: %w", path, err)
		}
		return nil
	}
	return h.Write(path, data, 0o600)
}

func (w *PromptsWhere) put(h *Held, path string, data []byte) { _ = w.set(h, path, data) }

type Backup struct {
	Stamp string `json:"stamp"`
	Bytes int    `json:"bytes"`
	Base  bool   `json:"base"`
}

func backupName(name string) string { return strings.ReplaceAll(name, "/", "-") + ".md." }

func baseBackupName(name string) string { return strings.ReplaceAll(name, "/", "-") + ".base.md." }

func (w *PromptsWhere) now() time.Time {
	if w.Env.Now != nil {
		return w.Env.Now().UTC()
	}
	return time.Now().UTC()
}

func (w *PromptsWhere) backup(h *Held, name string, override, base []byte) (string, error) {
	if stamps := w.stamps(name); len(stamps) > 0 {
		o, b, err := w.ReadBackup(name, stamps[len(stamps)-1])
		if err == nil && bytes.Equal(o, override) && (b == nil) == (base == nil) && bytes.Equal(b, base) {
			return "", nil
		}
	}
	dir := BackupDir(w.Admin.Home)
	stamp := w.now().Format(stampLayout)
	if err := h.Write(filepath.Join(dir, backupName(name)+stamp), override, 0o600); err != nil {
		return "", err
	}
	if base != nil {
		if err := h.Write(filepath.Join(dir, baseBackupName(name)+stamp), base, 0o600); err != nil {
			w.dropBackup(h, name, stamp)
			return "", err
		}
	}
	return stamp, nil
}

func (w *PromptsWhere) dropBackup(h *Held, name, stamp string) {
	dir := BackupDir(w.Admin.Home)
	_ = h.Remove(filepath.Join(dir, backupName(name)+stamp))
	_ = h.Remove(filepath.Join(dir, baseBackupName(name)+stamp))
}

// PruneBackups runs once an apply started, so applies that never start cannot push the history out.
func (w *PromptsWhere) PruneBackups(h *Held, name string) {
	stamps := w.stamps(name)
	for len(stamps) > BackupsKept {
		w.dropBackup(h, name, stamps[0])
		stamps = stamps[1:]
	}
}

func (w *PromptsWhere) stamps(name string) []string {
	entries, err := w.Env.FS.ReadDir(BackupDir(w.Admin.Home))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if stamp, ok := strings.CutPrefix(e.Name(), backupName(name)); ok && e.Type().IsRegular() && validStamp(stamp) {
			out = append(out, stamp)
		}
	}
	sort.Strings(out)
	return out
}

func validStamp(s string) bool { _, err := StampTime(s); return err == nil }

// StampTime is when the backup stamped s was kept (UTC).
func StampTime(s string) (time.Time, error) { return time.Parse(stampLayout, s) }

func (w *PromptsWhere) Backups(name string) ([]Backup, error) {
	if _, err := prompt(name); err != nil {
		return nil, err
	}
	dir := BackupDir(w.Admin.Home)
	stamps := w.stamps(name)
	out := []Backup{}
	for i := len(stamps) - 1; i >= 0; i-- {
		info, err := w.Env.FS.Lstat(filepath.Join(dir, backupName(name)+stamps[i]))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		_, berr := w.Env.FS.Lstat(filepath.Join(dir, baseBackupName(name)+stamps[i]))
		out = append(out, Backup{Stamp: stamps[i], Bytes: int(info.Size()), Base: berr == nil})
	}
	return out, nil
}

func (w *PromptsWhere) ReadBackup(name, stamp string) (override, base []byte, err error) {
	if _, err := prompt(name); err != nil {
		return nil, nil, err
	}
	if !validStamp(stamp) {
		return nil, nil, fmt.Errorf("%q is not a backup stamp like 20261119T213000.000Z. Run sudo abox prompts backups %s to list them", stamp, name)
	}
	dir := BackupDir(w.Admin.Home)
	override, err = w.readRegular(filepath.Join(dir, backupName(name)+stamp))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("%s has no backup %s", name, stamp)
	}
	if err != nil {
		return nil, nil, err
	}
	base, err = w.readRegular(filepath.Join(dir, baseBackupName(name)+stamp))
	if errors.Is(err, fs.ErrNotExist) {
		return override, nil, nil
	}
	return override, base, err
}

func (w *PromptsWhere) readRegular(path string) ([]byte, error) {
	info, err := w.Env.FS.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := w.Env.FS.ReadFileLimit(path, box.PromptFileLimit)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	return data, nil
}

type PromptsPlanned struct {
	Plan   *apply.Plan `json:"plan"`
	Digest string      `json:"digest"`
}

type PromptsApplied struct {
	Plan           *apply.Plan `json:"plan"`
	Applied        bool        `json:"applied"`
	Restarted      []string    `json:"restarted"`
	Reloaded       []string    `json:"reloaded,omitempty"`
	DeployedBackup string      `json:"deployed_backup,omitempty"`
}

type PromptBusyError struct{ Err error }

func (e *PromptBusyError) Error() string { return e.Err.Error() }

func (e *PromptBusyError) Unwrap() error { return e.Err }

type InvalidError struct{ Plan *apply.Plan }

func (e *InvalidError) Error() string {
	return "the change is not valid: " + ProblemWords(e.Plan.Problems)
}

type StaleError struct{ Planned *PromptsPlanned }

func (e *StaleError) Error() string {
	return "the prompts or the configuration changed since the plan. Plan it again"
}

func ProblemWords(problems []box.Problem) string {
	words := make([]string, 0, len(problems))
	for _, p := range problems {
		if p.Path == "" {
			words = append(words, p.Message)
			continue
		}
		words = append(words, p.Path+": "+p.Message)
	}
	return strings.Join(words, "; ")
}

func (w *PromptsWhere) box(ctx context.Context) (*apply.Box, string, error) {
	if w.NewBox != nil {
		return w.NewBox(ctx)
	}
	return ApplyBox(ctx, w.Env, "")
}

// Plan makes the change in a private copy, writing nothing; its digest makes a later change refuse the apply.
func (w *PromptsWhere) Plan(ctx context.Context, c Change) (*PromptsPlanned, error) {
	if _, err := prompt(c.Name); err != nil {
		return nil, err
	}
	entries, problems, err := apply.ReadPromptEntries(w.Env.FS, w.Source)
	if err != nil {
		return nil, err
	}
	if problems != nil {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	dir, err := w.Env.FS.MkdirTemp(w.Env.Getenv("TMPDIR"), "abox-prompts-plan-*")
	if err != nil {
		return nil, fmt.Errorf("could not make a temporary directory: %w", err)
	}
	defer func() { _ = w.Env.FS.RemoveAll(dir) }()
	staged := filepath.Join(dir, "prompts")
	if err := w.Env.FS.EnsureDir(staged, 0o700); err != nil {
		return nil, err
	}
	rel, baseRel := c.Name+".md", "base/"+c.Name+".md"
	state := sha256.New()
	for _, e := range entries {
		if e.Path == rel || e.Path == baseRel {
			fmt.Fprintf(state, "%d:%s:%d:%d:", len(e.Path), e.Path, e.Kind, len(e.Data))
			state.Write(e.Data)
			continue
		}
		to := filepath.Join(staged, filepath.FromSlash(e.Path))
		switch e.Kind {
		case box.EntryDir:
			err = w.Env.FS.EnsureDir(to, 0o700)
		case box.EntryFile:
			err = w.Env.FS.WriteFile(to, e.Data, 0o600)
		default:
			return nil, fmt.Errorf("%s: only plain files and directories are allowed. A link, a device or a second name of a file is refused",
				path.Join(w.Source, e.Path))
		}
		if err != nil {
			return nil, fmt.Errorf("could not stage %s: %w", e.Path, err)
		}
	}
	for _, f := range []struct {
		rel  string
		data []byte
	}{{rel, c.Override}, {baseRel, c.Base}} {
		if f.data == nil {
			continue
		}
		to := filepath.Join(staged, filepath.FromSlash(f.rel))
		for _, d := range parents(staged, filepath.Dir(to)) {
			if err := w.Env.FS.EnsureDir(d, 0o700); err != nil {
				return nil, fmt.Errorf("could not stage %s: %w", f.rel, err)
			}
		}
		if err := w.Env.FS.WriteFile(to, f.data, 0o600); err != nil {
			return nil, fmt.Errorf("could not stage %s: %w", f.rel, err)
		}
	}
	b, source, err := w.box(ctx)
	if err != nil {
		return nil, err
	}
	b.PromptsSource = staged
	p := b.PlanFor(source)
	named(p, staged, w.Source)
	out := &PromptsPlanned{Plan: p}
	if p.Valid {
		sum := sha256.Sum256([]byte(p.Digest + ":" + hex.EncodeToString(state.Sum(nil))))
		out.Digest = hex.EncodeToString(sum[:])
	}
	return out, nil
}

func parents(root, dir string) []string {
	var out []string
	for at := dir; at != root && len(at) > len(root); at = filepath.Dir(at) {
		out = append([]string{at}, out...)
	}
	return out
}

func named(p *apply.Plan, staged, source string) {
	if pp := p.Prompts; pp != nil {
		pp.Source = source
		for i := range pp.Changes {
			for j, l := range pp.Changes[i].Diff {
				pp.Changes[i].Diff[j] = strings.ReplaceAll(l, staged, source)
			}
		}
	}
	for i := range p.Problems {
		p.Problems[i].Path = strings.ReplaceAll(p.Problems[i].Path, staged, source)
		p.Problems[i].Message = strings.ReplaceAll(p.Problems[i].Message, staged, source)
	}
}

// Apply re-plans (StaleError, InvalidError), writes and applies; an apply that never started puts the prompt back.
func (w *PromptsWhere) Apply(ctx context.Context, c Change, digest string, holder Holder) (*PromptsApplied, error) {
	held, err := w.Hold(ctx, c.Name, holder)
	if err != nil {
		return nil, err
	}
	defer held.Release()
	return w.ApplyHeld(ctx, held, c, digest)
}

func (w *PromptsWhere) ApplyHeld(ctx context.Context, held *Held, c Change, digest string) (*PromptsApplied, error) {
	lock, err := sys.AcquireApplyLock(ctx, w.P.Etc, w.Env.Getenv, engine.ApplyLockWait)
	if err != nil {
		return nil, &PromptBusyError{Err: err}
	}
	defer lock.Release()
	planned, err := w.Plan(ctx, c)
	if err != nil {
		return nil, err
	}
	if !planned.Plan.Valid {
		return nil, &InvalidError{Plan: planned.Plan}
	}
	if planned.Digest != digest {
		return nil, &StaleError{Planned: planned}
	}
	undo, err := w.Change(held, c)
	if err != nil {
		undo()
		return nil, err
	}
	b, source, err := w.box(ctx)
	if err != nil {
		undo()
		return nil, err
	}
	b.PromptsSource = w.Source
	b.Expect = planned.Plan.Digest
	run := w.Run
	if run == nil {
		run = engine.ApplyLocked
	}
	res := &PromptsApplied{Plan: planned.Plan, Restarted: []string{}}
	err = run(ctx, b, source)
	res.Restarted = append(res.Restarted, b.Restarted...)
	res.Reloaded = b.Reloaded
	res.DeployedBackup = b.Backup
	if err != nil && !b.Started {
		undo()
		return res, err
	}
	w.PruneBackups(held, c.Name)
	if err != nil {
		return res, err
	}
	res.Applied = true
	return res, nil
}
