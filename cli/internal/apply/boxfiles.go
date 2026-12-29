package apply

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The Box's files: the configuration's checks, root's folders and files with their backups, the accounts' homes.

// ErrSaid is a step that failed after saying why on the error stream: the command exits 1 and adds nothing.
var ErrSaid = errors.New("failed. See the messages above")

// harnessBackups: the backups a harness's rendered file keeps.
const harnessBackups = 1

func CheckConfigFile(files sys.FS, path string) (any, []string) {
	if info, err := files.Stat(path); err != nil || !info.Mode().IsRegular() {
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil, []string{path + ": file not found"}
		}
		return nil, []string{fmt.Sprintf("could not read %s: %v", path, err)}
	}
	data, err := files.ReadFile(path)
	if err != nil {
		return nil, []string{fmt.Sprintf("could not read %s: %v", path, err)}
	}
	return box.CheckConfig(path, data)
}

func CheckConfigFileIn(files sys.FS, path, tree string, p box.Paths) (any, []string) {
	doc, lines, _ := CheckConfigFileLeftOut(files, path, tree, p)
	return doc, lines
}

func CheckConfigFileLeftOut(files sys.FS, path, tree string, p box.Paths) (any, []string, []string) {
	doc, lines := CheckConfigFile(files, path)
	if lines != nil {
		return doc, lines, nil
	}
	lines, leftOut := checkExtensions(files, tree, p, path, box.ConfigFrom(doc))
	return doc, lines, leftOut
}

func CheckExtensions(files sys.FS, tree string, p box.Paths, name string, cfg *box.Config) []string {
	lines, _ := checkExtensions(files, tree, p, name, cfg)
	return lines
}

func checkExtensions(files sys.FS, tree string, p box.Paths, name string, cfg *box.Config) ([]string, []string) {
	dir := CatalogDir(tree)
	cat, problems := Catalog(files, tree, p)
	var leftOut []string
	if problems == nil {
		problems = ext.CheckConfig(cat, cfg)
		if problems == nil {
			problems = skillClashes(files, p, cat, cfg)
		}
		if problems == nil {
			return nil, nil
		}
		var ids []string
		var only bool
		if problems, ids, only = ext.LeftOut(cat, problems, Outside(files, tree, p)); only {
			leftOut = ids
		}
	} else {
		problems = append([]string{"the extension catalog " + dir + " has problems:"}, problems...)
	}
	lines := []string{name + ": the extensions are not valid"}
	for _, p := range problems {
		lines = append(lines, "  "+p)
	}
	return lines, leftOut
}

func (b *Box) say(lines []string) {
	if len(lines) > 0 {
		fmt.Fprintln(b.S.Err, strings.Join(lines, "\n"))
	}
}

func (b *Box) EnsureRootDir(dir string, mode fs.FileMode) error {
	return b.EnsureOwnedDir(dir, "root", "root", mode)
}

type extSkill struct{ name, dir, ext string }

// extensionSkills: the configured extensions' skills, sorted by name.
func (b *Box) extensionSkills() []extSkill {
	exts := ReadConfig(b.S.FS, b.P.ConfigDeployed).Extensions
	if exts == nil {
		return nil
	}
	cat, _ := Catalog(b.S.FS, b.Src, b.P)
	var out []extSkill
	for _, e := range exts {
		id := e.ID
		m := cat[id]
		if m == nil {
			continue
		}
		for _, name := range m.Skills {
			out = append(out, extSkill{name, filepath.Join(m.Dir, "skills", name), id})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// backUp keeps dest as dest.bak.<UTC> (a hard link) when body differs.
func (b *Box) backUp(dest string, body []byte) error {
	info, err := b.S.FS.Stat(dest)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if old, err := b.S.FS.ReadFile(dest); err == nil && bytes.Equal(old, body) {
		return nil
	}
	now := time.Now
	if b.S.Now != nil {
		now = b.S.Now
	}
	backup := dest + ".bak." + now().UTC().Format("20060102T150405Z")
	if err := b.S.FS.Remove(backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := b.S.FS.Link(dest, backup); err != nil {
		return fmt.Errorf("could not keep %s: %w", backup, err)
	}
	b.Info("previous managed config saved as %s", backup)
	entries, err := b.S.FS.ReadDir(filepath.Dir(dest))
	if err != nil {
		return nil
	}
	type kept struct {
		path string
		at   time.Time
	}
	var backups []kept
	prefix := filepath.Base(dest) + ".bak."
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		p := filepath.Join(filepath.Dir(dest), e.Name())
		if i, err := b.S.FS.Lstat(p); err == nil {
			backups = append(backups, kept{p, i.ModTime()})
		}
	}
	sort.Slice(backups, func(i, j int) bool {
		if !backups[i].at.Equal(backups[j].at) {
			return backups[i].at.After(backups[j].at)
		}
		return backups[i].path < backups[j].path
	})
	for i := harnessBackups; i < len(backups); i++ {
		b.remove(backups[i].path)
	}
	return nil
}

// removeBackups: backUp's backups of dest (a dropped file takes them with it).
func (b *Box) removeBackups(dest string) {
	entries, err := b.S.FS.ReadDir(filepath.Dir(dest))
	if err != nil {
		return
	}
	prefix := filepath.Base(dest) + ".bak."
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && e.Type().IsRegular() {
			b.remove(filepath.Join(filepath.Dir(dest), e.Name()))
		}
	}
}

func (b *Box) isDir(path string) bool {
	info, err := b.S.FS.Stat(path)
	return err == nil && info.IsDir()
}

func (b *Box) openAccountHome(user, uidText, group, home string) (*sys.Home, error) {
	uid, gid := -1, -1
	if b.Owners {
		u, err := strconv.Atoi(uidText)
		if err != nil {
			return nil, fmt.Errorf("user %s does not exist", user)
		}
		id, ok := sys.LookupGroupID(b.ctx(), b.S.Runner, group)
		g, gerr := strconv.Atoi(id)
		if !ok || gerr != nil {
			return nil, fmt.Errorf("group %s does not exist", group)
		}
		uid, gid = u, g
	}
	return sys.OpenHome(home, uid, gid)
}

func (b *Box) serviceHome() (*sys.Home, error) {
	return b.openAccountHome(b.P.User, b.P.UID, b.P.Group, b.P.Home)
}

func (b *Box) AgentsHome() (*sys.Home, error) { return b.agentsHome() }

func (b *Box) ServiceHome() (*sys.Home, error) { return b.serviceHome() }

func (b *Box) agentsHome() (*sys.Home, error) {
	a := b.Agents()
	return b.openAccountHome(a.User, a.UID, a.Group, a.Home)
}

func (b *Box) walkFiles(dir string, fn func(rel string)) error {
	var walk func(rel string) error
	walk = func(rel string) error {
		entries, err := b.S.FS.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		for _, e := range entries {
			r := path.Join(rel, e.Name())
			if e.IsDir() {
				if err := walk(r); err != nil {
					return err
				}
				continue
			}
			fn(r)
		}
		return nil
	}
	return walk("")
}
