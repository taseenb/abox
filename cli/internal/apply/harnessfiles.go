package apply

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's files: the active harness's `render` export answers its whole configuration ({ files: { REL: content
// }, problems, notes }, paths relative to its config folder) and the core writes it. Every path must stay inside the
// folder (no absolute path, no "..", no link on the way or at the end); each file is written atomically, root's and
// read-only, keeping its last backup; the harness restarts (or the restart is owed to the runs) only when the
// rendered bytes' digest changed. Render problems refuse the apply. Nothing here knows a harness by name.

// HarnessRender is a harness's render answer.
type HarnessRender struct {
	Files    map[string]string `json:"files"`
	Home     map[string]string `json:"home"`
	Problems []string          `json:"problems"`
	Notes    []string          `json:"notes"`
	// Admin: its answer when the request carries the admin tree
	Admin *AdminAnswer `json:"admin,omitempty"`
	// Restart: the config folder paths the harness reads at start (its restart inputs, with provider-env); none: any
	// change of the folder restarts it
	Restart []string `json:"restart,omitempty"`
}

// HarnessFiles is what a render does to the folder: files added, changed, unchanged and removed (sorted relative paths,
// a home file as ~/REL), its notes, and the rendered bytes' digests before and after.
type HarnessFiles struct {
	Dir                           string
	Added, Changed, Same, Removed []string
	Notes                         []string
	DigestBefore, Digest          string
}

// Differs reports whether the render changes the folder's bytes.
func (f HarnessFiles) Differs() bool { return f.DigestBefore != f.Digest }

// Lines are the plan's lines: the file difference, then the notes.
func (f HarnessFiles) Lines() []string {
	var out []string
	for _, rel := range f.Added {
		out = append(out, "add "+rel)
	}
	for _, rel := range f.Changed {
		out = append(out, "change "+rel)
	}
	for _, rel := range f.Removed {
		out = append(out, "remove "+rel)
	}
	for _, n := range f.Notes {
		out = append(out, "note: "+n)
	}
	return out
}

// HarnessConfigDir is the root-owned folder a harness's render writes into and its service reads.
func HarnessConfigDir(p box.Paths, id string) string { return ext.HarnessConfigDir(p, id) }

// harnessRenderMax: the most a render's files may hold together (each at most harnessFileMax).
const harnessRenderMax = 16 << 20

// ParseHarnessRender reads a render answer, refusing oversized files, duplicate names and mistyped fields.
func ParseHarnessRender(raw []byte) (HarnessRender, error) {
	var r HarnessRender
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("the render answer is not { files, problems, notes }: %w", err)
	}
	total := 0
	for _, set := range []map[string]string{r.Files, r.Home} {
		for rel, text := range set {
			if len(text) > harnessFileMax {
				return r, fmt.Errorf("the render's %s holds more than %d bytes", rel, harnessFileMax)
			}
			total += len(text)
		}
	}
	if total > harnessRenderMax {
		return r, fmt.Errorf("the render's files hold more than %d bytes together", harnessRenderMax)
	}
	for _, rel := range r.Restart {
		if rel == "" || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.Contains(rel, `\`) {
			return r, fmt.Errorf("the render's restart %q is not a path inside its folder", rel)
		}
	}
	return r, nil
}

// harnessPath: rel's place in dir, or why it is refused: empty, absolute or non-local, a backup's name, a link or
// non-folder on the way, or a link or non-file at the end.
func (b *Box) harnessPath(dir, rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, `\`) || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return "", fmt.Errorf("%q is not a path inside %s", rel, dir)
	}
	if strings.Contains(filepath.Base(rel), ".bak.") {
		return "", fmt.Errorf("%q is the name of a backup", rel)
	}
	cur := dir
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := b.S.FS.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(dir, rel), nil
		}
		if err != nil {
			return "", err
		}
		last := i == len(parts)-1
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			return "", fmt.Errorf("%q goes through a symbolic link: %s", rel, cur)
		case !last && !info.IsDir(), last && !info.Mode().IsRegular():
			return "", fmt.Errorf("%q: %s is not a %s", rel, cur, map[bool]string{true: "file", false: "folder"}[last])
		}
	}
	return filepath.Join(dir, rel), nil
}

// PlanHarnessFiles computes, read only, what writing r does: r.Files is dir's whole set (unnamed files are removed;
// backups stay), and r.Home goes into the agents' home, each key one of targets, inside its extension's ~/.ID. Render
// problems and a refused path are an error.
func (b *Box) PlanHarnessFiles(dir string, r HarnessRender, targets map[string]string) (HarnessFiles, error) {
	f := HarnessFiles{Dir: dir, Notes: r.Notes}
	if len(r.Problems) > 0 {
		return f, fmt.Errorf("the harness's render refused the configuration:\n  %s", strings.Join(r.Problems, "\n  "))
	}
	if info, err := b.S.FS.Lstat(dir); err == nil && !info.IsDir() {
		return f, fmt.Errorf("refusing to manage %s: not a folder", dir)
	}
	before, after := sha256.New(), sha256.New()
	for _, rel := range sortedKeys(r.Files) {
		path, err := b.harnessPath(dir, rel)
		if err != nil {
			return f, fmt.Errorf("the harness's render: %w", err)
		}
		old, err := b.S.FS.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return f, err
		}
		f.compare(before, after, rel, old, err == nil, []byte(r.Files[rel]))
	}
	gone, err := b.harnessFilesGone(dir, "", r.Files)
	if err != nil {
		return f, err
	}
	for _, rel := range gone {
		old, _ := b.S.FS.ReadFile(filepath.Join(dir, rel))
		frame(before, "+"+rel, old)
		f.Removed = append(f.Removed, rel)
	}
	if len(r.Home) > 0 {
		home, err := b.agentsHome()
		if err != nil {
			return f, err
		}
		defer func() { _ = home.Close() }()
		homeDir := b.Agents().Home
		for _, rel := range sortedKeys(r.Home) {
			path, err := homeTarget(homeDir, rel, targets)
			if err != nil {
				return f, fmt.Errorf("the harness's render: %w", err)
			}
			old, err := home.ReadRegularLimit(path, int64(len(r.Home[rel]))+1)
			had := err == nil
			if info, lerr := home.Lstat(path); had && (lerr != nil || info.Mode().Perm() != 0o600) {
				old = nil // a mode to fix is a change
			}
			f.compare(before, after, "~/"+rel, old, had, []byte(r.Home[rel]))
		}
	}
	f.DigestBefore, f.Digest = "sha256:"+hex.EncodeToString(before.Sum(nil)), "sha256:"+hex.EncodeToString(after.Sum(nil))
	return f, nil
}

func (f *HarnessFiles) compare(before, after hash.Hash, rel string, old []byte, had bool, body []byte) {
	switch {
	case !had:
		f.Added = append(f.Added, rel)
		frame(before, "-"+rel, nil) // missing: not an empty file
	case bytes.Equal(old, body):
		f.Same = append(f.Same, rel)
		frame(before, "+"+rel, old)
	default:
		f.Changed = append(f.Changed, rel)
		frame(before, "+"+rel, old)
	}
	frame(after, "+"+rel, body)
}

func sortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

// harnessFilesGone: dir's files below sub the render does not name, backups excluded; a link counts as a file (removed,
// never followed).
func (b *Box) harnessFilesGone(dir, sub string, files map[string]string) ([]string, error) {
	entries, err := b.S.FS.ReadDir(filepath.Join(dir, sub))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		rel := filepath.Join(sub, e.Name())
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			more, err := b.harnessFilesGone(dir, rel, files)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
			continue
		}
		if _, ok := files[rel]; !ok && !strings.Contains(e.Name(), ".bak.") {
			out = append(out, rel)
		}
	}
	return out, nil
}

// homeTarget: rel's path in the agents' home when targets names it, inside its extension's ~/.ID/.
func homeTarget(homeDir, rel string, targets map[string]string) (string, error) {
	id, ok := targets[rel]
	if !ok || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return "", fmt.Errorf("~/%s is not a plugin configuration that an extension declares", rel)
	}
	ns := strings.TrimPrefix(ext.Namespace(id), "~/") + string(filepath.Separator)
	if !strings.HasPrefix(rel, ns) {
		return "", fmt.Errorf("~/%s is outside the %s extension's ~/%s", rel, id, ns)
	}
	return ext.InHome(homeDir, rel), nil
}

// WriteHarnessFiles writes r after PlanHarnessFiles's checks (nothing on failure): each added or changed file of dir
// atomically, root's 0444, previous bytes backed up, each recorded in the instance manifest; each home file the agents'
// 0600, through the home (no link followed).
func (b *Box) WriteHarnessFiles(dir string, r HarnessRender, targets map[string]string) (HarnessFiles, error) {
	f, err := b.PlanHarnessFiles(dir, r, targets)
	if err != nil {
		return f, err
	}
	if err := b.EnsureRootDir(dir, 0o755); err != nil {
		return f, err
	}
	var home *sys.Home
	defer func() {
		if home != nil {
			_ = home.Close()
		}
	}()
	var written []string
	for _, rel := range append(append([]string{}, f.Added...), f.Changed...) {
		if hrel, ok := strings.CutPrefix(rel, "~/"); ok {
			if home == nil {
				if home, err = b.agentsHome(); err != nil {
					return f, err
				}
			}
			homeDir := b.Agents().Home
			path, err := homeTarget(homeDir, hrel, targets)
			if err != nil {
				return f, err
			}
			if err := EnsureNamespaceDirs(home, homeDir, targets[hrel], filepath.Dir(path)); err != nil {
				return f, err
			}
			if err := home.WriteFile(path, []byte(r.Home[hrel]), 0o600); err != nil {
				return f, err
			}
			continue
		}
		path, err := b.harnessPath(dir, rel)
		if err != nil {
			return f, err
		}
		if err := b.ensureRootDirs(dir, filepath.Dir(path)); err != nil {
			return f, err
		}
		body := []byte(r.Files[rel])
		if err := b.backUp(path, body); err != nil {
			return f, err
		}
		if err := b.WriteRoot(path, body, 0o444); err != nil {
			return f, err
		}
		written = append(written, path)
	}
	var removed []string
	for _, rel := range f.Removed {
		b.remove(filepath.Join(dir, rel))
		b.removeBackups(filepath.Join(dir, rel))
		removed = append(removed, filepath.Join(dir, rel))
		// emptied folders go too: the harness reads every folder of its own, so a stray one is never left
		for sub := filepath.Dir(rel); sub != "."; sub = filepath.Dir(sub) {
			if entries, err := b.S.FS.ReadDir(filepath.Join(dir, sub)); err != nil || len(entries) > 0 || b.S.FS.Remove(filepath.Join(dir, sub)) != nil {
				break
			}
		}
	}
	// one record write (the doctor's drift check reads every recorded file)
	if len(written)+len(removed) > 0 {
		if err := b.Record(func(in *box.Instance) error {
			for _, path := range written {
				in.AddFile(path, "file", "")
			}
			for _, path := range removed {
				in.RemoveFile(path)
			}
			return nil
		}); err != nil {
			return f, err
		}
	}
	return f, nil
}

// homeTargets: the plugin configurations desired extensions declare for harness id, by home-relative target, with
// their extension's id.
func homeTargets(cat ext.Catalog, desired ext.Desired, id string) map[string]string {
	out := map[string]string{}
	for eid := range desired {
		m := cat[eid]
		if m == nil || m.Harness[id] == nil {
			continue
		}
		for _, p := range m.Harness[id].Plugins {
			if p.Config != nil {
				out[strings.TrimPrefix(p.Config.Target, "~/")] = eid
			}
		}
	}
	return out
}
