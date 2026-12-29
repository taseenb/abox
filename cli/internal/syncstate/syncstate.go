// Package syncstate is the engine of abox's two-sided syncs (`abox skills sync`, `config sync`): a manifest per side
// (each file's sha256 by path), the three-way plan against the last sync's manifest, conflicts settled by --prefer or a
// question, and the backup of what a sync replaces.
package syncstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Manifest maps a file's slash path (relative to the synced folder) to its content's hex sha256.
type Manifest map[string]string

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Digest names the manifest as a whole: equal manifests have equal digests.
func (m Manifest) Digest() string {
	h := sha256.New()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		fmt.Fprintf(h, "%d:%s:%s\n", len(k), k, m[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Plan: Push to the box, Pull from it, Conflicts changed differently on both; sorted; absent at source means removed.
type Plan struct {
	Push      []string `json:"push,omitempty"`
	Pull      []string `json:"pull,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
}

func (p Plan) Empty() bool { return len(p.Push) == 0 && len(p.Pull) == 0 && len(p.Conflicts) == 0 }

// Shared is the manifest that both sides share once p is done: each file's hash as the sync leaves it.
func (p Plan) Shared(base, local, box Manifest) Manifest {
	next := Manifest{}
	for _, m := range []Manifest{base, local, box} {
		for k := range m {
			h := base[k]
			switch {
			case slices.Contains(p.Push, k):
				h = local[k]
			case slices.Contains(p.Pull, k):
				h = box[k]
			case local[k] == box[k]:
				h = local[k]
			}
			if h != "" {
				next[k] = h
			}
		}
	}
	return next
}

// Way names file k in the list of what moves: a file that its source does not have is removed.
func Way(k string, source Manifest) string {
	if _, ok := source[k]; ok {
		return k
	}
	return k + " (removed)"
}

// Three: same on both is nothing, changed on one side goes that way, changed differently on both conflicts.
func Three(base, local, box Manifest) Plan {
	keys := map[string]bool{}
	for _, m := range []Manifest{base, local, box} {
		for k := range m {
			keys[k] = true
		}
	}
	var p Plan
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		b, l, x := base[k], local[k], box[k]
		switch {
		case l == x:
		case x == b:
			p.Push = append(p.Push, k)
		case l == b:
			p.Pull = append(p.Pull, k)
		default:
			p.Conflicts = append(p.Conflicts, k)
		}
	}
	return p
}

const (
	PreferLocal = "local"
	PreferBox   = "box"
)

// ErrUnresolved: conflicts with no --prefer and nobody to ask; nothing is synced.
var ErrUnresolved = errors.New("unresolved conflicts")

type unresolved struct{ keys []string }

func (u *unresolved) Error() string {
	return fmt.Sprintf("changed on both sides: %s; run it on a terminal to choose, or give --prefer local|box: nothing was synced",
		strings.Join(u.keys, ", "))
}

func (u *unresolved) Unwrap() error { return ErrUnresolved }

// ErrCancelled: the person answered a conflict's question with [s]kip, which cancels the whole sync: nothing is synced.
var ErrCancelled = errors.New("the sync was cancelled")

// Asker answers one conflict: PreferLocal or PreferBox, else an error (ErrCancelled, sys.ErrInterrupted).
type Asker func(key string) (string, error)

// asks: how many times a conflict's question is asked when the answer is none of its words; then the sync is cancelled.
const asks = 3

// Ask asks about key, changed here and on box: [l]ocal or [b]ox; [s]kip cancels the sync (ErrCancelled), and so do
// Ctrl-D on an empty line (sys.ErrNoInput) and an unknown answer asked again until asks runs out. Any other prompt
// error (Ctrl-C: sys.ErrInterrupted) passes through.
func Ask(p sys.Prompter, key, box string) (string, error) {
	q := fmt.Sprintf("%s changed here and on %s. Which copy do you keep, [l]ocal or [b]ox? [s]kip cancels the sync: ", key, box)
	for range asks {
		answer, err := p.Ask(q)
		if errors.Is(err, sys.ErrNoInput) {
			return "", ErrCancelled
		}
		if err != nil {
			return "", err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "l", "local":
			return PreferLocal, nil
		case "b", "box":
			return PreferBox, nil
		case "s", "skip":
			return "", ErrCancelled
		}
	}
	return "", ErrCancelled
}

// Resolve settles every conflict by prefer, else by ask; with neither the plan is refused (ErrUnresolved), and an
// asker's error (ErrCancelled) ends it.
func Resolve(p Plan, prefer string, ask Asker) (Plan, error) {
	if prefer != "" && prefer != PreferLocal && prefer != PreferBox {
		return Plan{}, fmt.Errorf("--prefer must be local or box, not %q", prefer)
	}
	if len(p.Conflicts) == 0 {
		return p, nil
	}
	if prefer == "" && ask == nil {
		return Plan{}, &unresolved{keys: p.Conflicts}
	}
	out := Plan{Push: slices.Clone(p.Push), Pull: slices.Clone(p.Pull)}
	for _, k := range p.Conflicts {
		way := prefer
		if way == "" {
			var err error
			if way, err = ask(k); err != nil {
				return Plan{}, err
			}
		}
		switch way {
		case PreferLocal:
			out.Push = append(out.Push, k)
		case PreferBox:
			out.Pull = append(out.Pull, k)
		default:
			return Plan{}, fmt.Errorf("%s: no side was chosen (%q)", k, way)
		}
	}
	slices.Sort(out.Push)
	slices.Sort(out.Pull)
	return out, nil
}

// Stamp names a backup folder: the UTC time, to the second.
func Stamp(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// Backup copies rels from from to to (0700, 0600) before a sync replaces them; missing skipped, non-files refused.
func Backup(fsys sys.FS, from, to string, rels []string) error {
	made := false
	for _, rel := range rels {
		src := filepath.Join(from, filepath.FromSlash(rel))
		info, err := fsys.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a plain file, so it was not backed up", src)
		}
		data, err := fsys.ReadFile(src)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, filepath.FromSlash(rel))
		if !made {
			if err := fsys.EnsureDir(to, 0o700); err != nil {
				return err
			}
			made = true
		}
		if err := mkdirs(fsys, to, filepath.Dir(dst)); err != nil {
			return err
		}
		if err := fsys.WriteFile(dst, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func mkdirs(fsys sys.FS, root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return err
	}
	at := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		if err := fsys.EnsureDir(at, 0o700); err != nil {
			return err
		}
	}
	return nil
}

type stateFile struct {
	V     int      `json:"v"`
	Files Manifest `json:"files"`
}

// Load reads a last-sync manifest; a missing file is empty (no sync yet).
func Load(fsys sys.FS, file string) (Manifest, error) {
	data, err := fsys.ReadFileLimit(file, 16<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s stateFile
	if err := json.Unmarshal(data, &s); err != nil || s.V != 1 {
		return nil, fmt.Errorf("%s is not a sync state that abox wrote. Remove it to start again", file)
	}
	if s.Files == nil {
		s.Files = Manifest{}
	}
	return s.Files, nil
}

func Save(fsys sys.FS, file string, m Manifest) error {
	dir := filepath.Dir(file)
	if _, err := fsys.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := EnsureDirs(fsys, dir); err != nil {
			return err
		}
	}
	if m == nil {
		m = Manifest{}
	}
	data, err := json.MarshalIndent(stateFile{V: 1, Files: m}, "", "  ")
	if err != nil {
		return err
	}
	return fsys.WriteFile(file, append(data, '\n'), 0o600)
}

// EnsureDirs makes dir and the folders above it that are missing, each 0700.
func EnsureDirs(fsys sys.FS, dir string) error {
	if _, err := fsys.Stat(dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := EnsureDirs(fsys, parent); err != nil {
			return err
		}
	}
	return fsys.EnsureDir(dir, 0o700)
}

// EnsureBelow makes dir, below root, and the folders between that are missing, each 0755; root itself is 0700.
func EnsureBelow(fsys sys.FS, root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("%s is not below %s", dir, root)
	}
	if err := EnsureDirs(fsys, root); err != nil || rel == "." {
		return err
	}
	at := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		if _, err := fsys.Stat(at); err == nil {
			continue
		}
		if err := fsys.EnsureDir(at, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// KeepFile copies the plain file src to dst (folders made 0700, file 0600): false when src is absent.
func KeepFile(fsys sys.FS, src, dst string) (bool, error) {
	info, err := fsys.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a plain file, so it was not backed up", src)
	}
	data, err := fsys.ReadFile(src)
	if err != nil {
		return false, err
	}
	return true, KeepData(fsys, data, dst)
}

func KeepData(fsys sys.FS, data []byte, dst string) error {
	if err := EnsureDirs(fsys, filepath.Dir(dst)); err != nil {
		return err
	}
	return fsys.WriteFile(dst, data, 0o600)
}
