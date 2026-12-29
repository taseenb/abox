package skills

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The store's owners: the admin's skills (abox skills add, sync) and an extension's (ext:ID).
const (
	OwnerAdmin = "admin"
	ownerExt   = "ext:"
)

func OwnerOf(id string) string { return ownerExt + id }

func ExtensionOf(owner string) string {
	if id, ok := strings.CutPrefix(owner, ownerExt); ok {
		return id
	}
	return ""
}

// Dir is where the agents read the store: AGENT_HOME/.agents/skills, the folder every harness lists. It is an empty
// root-owned mount point: the agents' units bind the store's real folder (box.SkillsStore, outside their home)
// read-only on it, so no rename in their home changes what a run reads.
func Dir(a box.AgentAccount) string { return filepath.Join(a.Home, ".agents", "skills") }

func ManifestFile(p box.Paths) string { return filepath.Join(p.StateDir, "skills", "manifest.json") }

type Record struct {
	Owner  string             `json:"owner"`
	Source string             `json:"source"`
	Files  syncstate.Manifest `json:"files"`
}

type Manifest struct {
	V      int               `json:"v"`
	Skills map[string]Record `json:"skills"`
}

// Store writes the store as root in its real folder Dir (box.SkillsStore, through Root: no link followed), folders 0755
// and files 0644, root's when Owners. Home is the agents' home (opened without following a link out): the mount point
// Mount and a harness's link to it.
type Store struct {
	FS       sys.FS
	Home     *sys.Home
	Root     *sys.Home
	Dir      string
	Mount    string
	Manifest string
	Backups  string
	Owners   bool
	// LinkRels: the harnesses' store links in the agents' home (their skills_link, box.HarnessSet.SkillsLinksOf)
	LinkRels []string
	Now      func() time.Time
	// Info: a line for the admin (nil: none).
	Info func(format string, a ...any)
}

// Open opens box p's store for root; Close releases it. The agents' home must exist.
func Open(fsys sys.FS, p box.Paths, a box.AgentAccount, owners bool, now func() time.Time) (*Store, error) {
	uid, gid := -1, -1
	if owners {
		uid, gid = 0, 0
	}
	if info, err := fsys.Lstat(a.Home); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the agents' home %s is not a folder. Run sudo abox doctor --fix", a.Home)
	}
	dir := box.SkillsStore(p)
	if err := ensureDirsMode(fsys, filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	h, err := sys.OpenHome(a.Home, uid, gid)
	if err != nil {
		return nil, err
	}
	root, err := sys.OpenHome(filepath.Dir(dir), uid, gid)
	if err != nil {
		_ = h.Close()
		return nil, err
	}
	var links []string
	if data, err := fsys.ReadFile(p.ConfigDeployed); err == nil {
		if doc, err := box.ParseDoc(data); err == nil {
			links = box.Harnesses().SkillsLinksOf(box.ConfigFrom(doc))
		}
	}
	return &Store{FS: fsys, Home: h, Root: root, Dir: dir, Mount: Dir(a), Manifest: ManifestFile(p),
		Backups: box.BackupsDir(p), Owners: owners, LinkRels: links, Now: now}, nil
}

func (s *Store) Close() { _ = s.Home.Close(); _ = s.Root.Close() }

func (s *Store) info(format string, a ...any) {
	if s.Info != nil {
		s.Info(format, a...)
	}
}

// Load reads the manifest; none is an empty store.
func (s *Store) Load() (Manifest, error) {
	m := Manifest{V: 1, Skills: map[string]Record{}}
	data, err := s.FS.ReadFileLimit(s.Manifest, 16<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil || m.V != 1 {
		return m, fmt.Errorf("%s is not a skills manifest that abox wrote", s.Manifest)
	}
	if m.Skills == nil {
		m.Skills = map[string]Record{}
	}
	return m, nil
}

func (s *Store) save(m Manifest) error {
	if err := s.FS.EnsureDir(filepath.Dir(s.Manifest), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return s.FS.WriteFile(s.Manifest, append(data, '\n'), 0o644)
}

// OnDisk names the store's skill folders (dot-names, a write's leftovers, left out).
func (s *Store) OnDisk() ([]string, error) {
	entries, err := s.Root.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") && e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Read reads a stored skill's files; a link or other non-file is an error (the mode check reports it).
func (s *Store) Read(name string) (map[string][]byte, error) {
	return readTree(s.Root, filepath.Join(s.Dir, name))
}

func readTree(h *sys.Home, top string) (map[string][]byte, error) {
	out := map[string][]byte{}
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := h.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p, r := filepath.Join(dir, e.Name()), path.Join(rel, e.Name())
			info, err := h.Lstat(p)
			if err != nil {
				return err
			}
			switch {
			case info.IsDir():
				if err := walk(p, r); err != nil {
					return err
				}
			case info.Mode().IsRegular():
				data, err := h.ReadRegularLimit(p, MaxBytes+1)
				if err != nil {
					return err
				}
				out[r] = data
			default:
				return fmt.Errorf("%s is not a plain file", p)
			}
		}
		return nil
	}
	if err := walk(top, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// Hashes: a stored skill's files' sha256, from disk (so a hand edit shows).
func Hashes(files map[string][]byte) syncstate.Manifest {
	out := syncstate.Manifest{}
	for rel, data := range files {
		out[rel] = syncstate.Hash(data)
	}
	return out
}

func (s *Store) ensureRoot() error {
	for _, d := range []string{filepath.Dir(s.Mount), s.Mount} {
		if err := s.Home.EnsureDir(d, 0o755); err != nil {
			return err
		}
	}
	if err := s.Root.EnsureDir(s.Dir, 0o755); err != nil {
		return err
	}
	return s.LinkHarness()
}

// Link makes the store's folder and the harness's link to it.
func (s *Store) Link() error { return s.ensureRoot() }

func suffix() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Put writes sk (checked again) as owner's, replacing the skill of that name: the new copy is made beside it and
// renamed in, then the mode check runs. The manifest is read before any disk change and saved once the new copy is in,
// even when the old cannot be removed.
func (s *Store) Put(sk Skill, owner, source string) error {
	if err := Check(&sk); err != nil {
		return err
	}
	m, err := s.Load()
	if err != nil {
		return err
	}
	if err := s.ensureRoot(); err != nil {
		return err
	}
	fresh := filepath.Join(s.Dir, "."+sk.Name+".new-"+suffix())
	if err := s.writeTree(fresh, sk.Files); err != nil {
		_ = s.Root.RemoveAll(fresh)
		return err
	}
	if err := s.Verify(fresh); err != nil {
		_ = s.Root.RemoveAll(fresh)
		return err
	}
	at := filepath.Join(s.Dir, sk.Name)
	old := ""
	if _, err := s.Root.Lstat(at); err == nil {
		old = filepath.Join(s.Dir, "."+sk.Name+".old-"+suffix())
		if err := s.Root.Rename(at, old); err != nil {
			_ = s.Root.RemoveAll(fresh)
			return err
		}
	}
	if err := s.Root.Rename(fresh, at); err != nil {
		if old != "" {
			_ = s.Root.Rename(old, at)
		}
		_ = s.Root.RemoveAll(fresh)
		return err
	}
	if old != "" {
		if err := s.Root.RemoveAll(old); err != nil {
			s.info("skill %s's replaced copy %s could not be removed: %v", sk.Name, old, err)
		}
	}
	m.Skills[sk.Name] = Record{Owner: owner, Source: source, Files: Hashes(sk.Files)}
	return s.save(m)
}

func (s *Store) writeTree(dir string, files map[string][]byte) error {
	if err := s.Root.EnsureDir(dir, 0o755); err != nil {
		return err
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		at := dir
		parts := strings.Split(rel, "/")
		for _, part := range parts[:len(parts)-1] {
			at = filepath.Join(at, part)
			if err := s.Root.EnsureDir(at, 0o755); err != nil {
				return err
			}
		}
		if err := s.Root.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), files[rel], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Drop removes a skill and its manifest row, the manifest read first (unreadable: nothing changes).
func (s *Store) Drop(name string) error {
	if !NameRule.MatchString(name) {
		return fmt.Errorf("%q is not a skill name", name)
	}
	m, err := s.Load()
	if err != nil {
		return err
	}
	if err := s.Root.RemoveAll(filepath.Join(s.Dir, name)); err != nil {
		return err
	}
	if _, ok := m.Skills[name]; !ok {
		return nil
	}
	delete(m.Skills, name)
	return s.save(m)
}

// Backup copies the named skills on disk to Backups/skills-STAMP/NAME/ (root's only); "" when none was there.
func (s *Store) Backup(names []string) (string, error) {
	to := filepath.Join(s.Backups, "skills-"+syncstate.Stamp(s.Now()))
	made := false
	for _, name := range names {
		if _, err := s.Root.Lstat(filepath.Join(s.Dir, name)); err != nil {
			continue
		}
		files, err := s.Read(name)
		if err != nil {
			return "", fmt.Errorf("cannot back up skill %s: %w", name, err)
		}
		if !made {
			if err := ensureDirs(s.FS, to); err != nil {
				return "", err
			}
			made = true
		}
		for _, rel := range slices.Sorted(maps.Keys(files)) {
			dst := filepath.Join(to, name, filepath.FromSlash(rel))
			if err := ensureDirs(s.FS, filepath.Dir(dst)); err != nil {
				return "", err
			}
			if err := s.FS.WriteFile(dst, files[rel], 0o600); err != nil {
				return "", err
			}
		}
	}
	if !made {
		return "", nil
	}
	return to, nil
}

func ensureDirs(fsys sys.FS, dir string) error { return ensureDirsMode(fsys, dir, 0o700) }

func ensureDirsMode(fsys sys.FS, dir string, mode fs.FileMode) error {
	if _, err := fsys.Stat(dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := ensureDirsMode(fsys, parent, mode); err != nil {
			return err
		}
	}
	return fsys.EnsureDir(dir, mode)
}

// Verify: folders 0755, files 0644, nothing else, root's when Owners: no write is left to the agents.
func (s *Store) Verify(dir string) error {
	var walk func(p string) error
	walk = func(p string) error {
		info, err := s.Root.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir() && info.Mode().Perm() != 0o755:
			return fmt.Errorf("%s has mode %04o, not 0755, so the agents could write it", p, info.Mode().Perm())
		case info.Mode().IsRegular() && info.Mode().Perm() != 0o644:
			return fmt.Errorf("%s has mode %04o, not 0644, so the agents could write it", p, info.Mode().Perm())
		case !info.IsDir() && !info.Mode().IsRegular():
			return fmt.Errorf("%s is not a plain file or folder", p)
		}
		if s.Owners {
			if uid, gid, ok := sys.FileOwner(info); !ok || uid != 0 || gid != 0 {
				return fmt.Errorf("%s is not owned by root", p)
			}
		}
		if !info.IsDir() {
			return nil
		}
		entries, err := s.Root.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := walk(filepath.Join(p, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(dir)
}

// ReadAdmin reads the admin's skills from the store without changing it: each one's files (a folder the manifest does not
// list is the admin's; an extension's is left out), and the manifest. Unread: the ones that cannot be read.
func ReadAdmin(fsys sys.FS, p box.Paths) (all map[string]map[string][]byte, m Manifest, unread []error, err error) {
	dir := box.SkillsStore(p)
	s := &Store{FS: fsys, Dir: dir, Manifest: ManifestFile(p)}
	all = map[string]map[string][]byte{}
	if m, err = s.Load(); err != nil {
		return nil, m, nil, err
	}
	s.Root, err = sys.OpenHome(filepath.Dir(dir), -1, -1)
	if errors.Is(err, fs.ErrNotExist) {
		return all, m, nil, nil
	}
	if err != nil {
		return nil, m, nil, err
	}
	defer func() { _ = s.Root.Close() }()
	names, err := s.OnDisk()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, m, nil, err
	}
	for _, name := range names {
		if r, ok := m.Skills[name]; ok && r.Owner != OwnerAdmin {
			continue
		}
		files, err := s.Read(name)
		if err != nil {
			unread = append(unread, fmt.Errorf("skill %s: %w", name, err))
			continue
		}
		all[name] = files
	}
	return all, m, unread, nil
}

// AdminDigest: the admin's skills' digest that `abox status` carries for a client's notice, hashed from the store's
// folders as `skills sync` reads them (ReadAdmin), "" when unreadable. Missing: the admin's manifest records with no file
// on the box (no folder, or an empty one), which the digest leaves out and status names (abox skills remove NAME drops
// one).
func AdminDigest(fsys sys.FS, p box.Paths) (digest string, missing []string) {
	all, m, unread, err := ReadAdmin(fsys, p)
	if err != nil || len(unread) > 0 {
		return "", nil
	}
	out := syncstate.Manifest{}
	for name, files := range all {
		for rel, h := range Hashes(files) {
			out[name+"/"+rel] = h
		}
	}
	for name, r := range m.Skills {
		if r.Owner == OwnerAdmin && len(all[name]) == 0 {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	return out.Digest(), missing
}
