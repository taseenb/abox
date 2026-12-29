// Package configsync names what `abox config sync` mirrors as one tree on each side: config.json, the prompt overrides
// (prompts/**) and the box's harness's admin tree (DIR/**, its admin.dir). The admin's side is ~/.abox/ (the client's
// own home with -b BOX, the admin's on the box); the box's is the deployed copy in /etc/abox/. Keys are paths below
// ~/.abox/; the engine is syncstate's.
package configsync

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

const (
	KeyConfig = "config.json"
	prompts   = "prompts"
	// MaxFile: no file of the synced tree is larger (config.json's own limit is smaller)
	MaxFile = 4 << 20
)

// Tree: the synced set on one side. AdminDir is the harness's admin.dir ("" none); Admin its folder here.
type Tree struct {
	Config, Prompts, Admin, AdminDir string
}

// BoxTree: the deployed copy (/etc/abox/config.json, /etc/abox/prompts/, /etc/abox/DIR-admin/).
func BoxTree(p box.Paths, adminDir string) Tree {
	t := Tree{Config: p.ConfigDeployed, Prompts: filepath.Join(p.Etc, "prompts"), AdminDir: adminDir}
	if adminDir != "" {
		t.Admin = filepath.Join(p.Etc, adminDir+"-admin")
	}
	return t
}

// HomeTree: the admin's files below home (~/.abox/config.json, ~/.abox/prompts/, ~/.abox/DIR/).
func HomeTree(home, adminDir string) Tree {
	dot := filepath.Join(home, ".abox")
	t := Tree{Config: filepath.Join(dot, KeyConfig), Prompts: filepath.Join(dot, prompts), AdminDir: adminDir}
	if adminDir != "" {
		t.Admin = filepath.Join(dot, adminDir)
	}
	return t
}

// BoxStateFile: the box's record of the last sync's manifest.
func BoxStateFile(p box.Paths) string { return box.ConfigSyncState(p) }

// BoxBaseFile: the box's config.json as of the last sync (the per-key merge's base).
func BoxBaseFile(p box.Paths) string { return filepath.Join(p.StateDir, "config-sync-base.json") }

// ClientBaseFile: this machine's copy of config.json as of the last sync with boxName.
func ClientBaseFile(home, boxName string) string {
	return filepath.Join(home, ".abox", "state", boxName, "config-base.json")
}

// ClientStateFile: this machine's record of the last sync with boxName.
func ClientStateFile(home, boxName string) string {
	return filepath.Join(home, ".abox", "state", boxName, "config.json")
}

// CheckKey: config.json, or a clean relative path below prompts/ or the admin tree's DIR/.
func (t Tree) CheckKey(key string) error {
	top, _, _ := strings.Cut(key, "/")
	if !CleanKey(key) || (key != KeyConfig && top != prompts && (t.AdminDir == "" || top != t.AdminDir)) {
		return fmt.Errorf("%q is not a file that abox config sync keeps. It keeps config.json, prompts/… and %s", key, t.adminWords())
	}
	return nil
}

// CleanKey: key has a key's shape (Tree.CheckKey says whether it is the tree's).
func CleanKey(key string) bool {
	if key == KeyConfig {
		return true
	}
	_, rest, ok := strings.Cut(key, "/")
	return ok && rest != "" && path.Clean(key) == key && !strings.HasPrefix(rest, "/") && !strings.Contains("/"+rest+"/", "/../") &&
		!strings.Contains("/"+rest+"/", "/./") && !strings.ContainsAny(key, "\\\x00")
}

func (t Tree) Path(key string) (string, error) {
	if err := t.CheckKey(key); err != nil {
		return "", err
	}
	if key == KeyConfig {
		return t.Config, nil
	}
	top, rest, _ := strings.Cut(key, "/")
	dir := t.Prompts
	if top != prompts {
		dir = t.Admin
	}
	return filepath.Join(dir, filepath.FromSlash(rest)), nil
}

// Read: the side's manifest (and bytes with content); a missing part is absent, a non-plain file refused.
func (t Tree) Read(fsys sys.FS, content bool) (syncstate.Manifest, map[string][]byte, error) {
	m := syncstate.Manifest{}
	var files map[string][]byte
	if content {
		files = map[string][]byte{}
	}
	add := func(key, file string) error {
		info, err := fsys.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a plain file. abox config sync keeps only plain files", file)
		}
		data, err := fsys.ReadFileLimit(file, MaxFile)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", file, err)
		}
		m[key] = syncstate.Hash(data)
		if content {
			files[key] = data
		}
		return nil
	}
	if err := add(KeyConfig, t.Config); err != nil {
		return nil, nil, err
	}
	var walk func(dir, prefix string) error
	walk = func(dir, prefix string) error {
		info, err := fsys.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
		entries, err := fsys.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			at := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if err := walk(at, prefix+e.Name()+"/"); err != nil {
					return err
				}
				continue
			}
			if err := add(prefix+e.Name(), at); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(t.Prompts, prompts+"/"); err != nil {
		return nil, nil, err
	}
	if t.AdminDir != "" {
		if err := walk(t.Admin, t.AdminDir+"/"); err != nil {
			return nil, nil, err
		}
	}
	return m, files, nil
}

func (t Tree) adminWords() string {
	if t.AdminDir == "" {
		return "no admin tree"
	}
	return t.AdminDir + "/…"
}

// Changed: the keys whose hash differs between a and b, sorted.
func Changed(a, b syncstate.Manifest) []string {
	p := syncstate.Three(a, a, b)
	return p.Pull
}

// Owed is a sync owed: What ("config" or "skills") changed Where ("here", "on the box", "here and on the box").
type Owed struct {
	What  string `json:"what"`
	Where string `json:"where"`
}

// Command is the sync that settles it, hint being this machine's command prefix for the box.
func (o Owed) Command(hint string) string { return hint + o.What + " sync" }

// Notice is the one line a command that reached boxName prints when a sync is owed (OwedSyncs); "" when none. hint is
// this machine's command prefix for the box.
func Notice(owed []Owed, hint string) string {
	parts := make([]string, 0, len(owed))
	for _, o := range owed {
		parts = append(parts, o.What+": changed "+o.Where+": "+o.Command(hint))
	}
	return strings.Join(parts, "; ")
}

// OwedSyncs: the box's config and skills digests ("" when not answered) and admin.dir against this machine's files and
// last-sync record; none when nothing is owed.
func OwedSyncs(fsys sys.FS, home, boxName, adminDir, configDigest, skillsDigest string) []Owed {
	var out []Owed
	if configDigest != "" {
		base, err := syncstate.Load(fsys, ClientStateFile(home, boxName))
		local, _, rerr := HomeTree(home, adminDir).Read(fsys, false)
		if err == nil && rerr == nil {
			if w := owed(base.Digest(), local.Digest(), configDigest); w != "" {
				out = append(out, Owed{"config", w})
			}
		}
	}
	if skillsDigest != "" {
		base, err := syncstate.Load(fsys, filepath.Join(home, ".abox", "state", boxName, "skills.json"))
		mine, rerr := skills.ReadAll(fsys, filepath.Join(home, ".abox", "skills"))
		if err == nil && rerr == nil {
			local := syncstate.Manifest{}
			for _, sk := range mine {
				for rel, data := range sk.Files {
					local[sk.Name+"/"+rel] = syncstate.Hash(data)
				}
			}
			if w := owed(base.Digest(), local.Digest(), skillsDigest); w != "" {
				out = append(out, Owed{"skills", w})
			}
		}
	}
	return out
}

func owed(base, local, box string) string {
	switch {
	case local == box:
		return ""
	case local != base && box != base:
		return "here and on the box"
	case local != base:
		return "here"
	}
	return "on the box"
}
