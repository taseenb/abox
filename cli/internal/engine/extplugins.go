package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The extensions' harness plugins, converged after packages and files: each tarball is fetched into the extension's
// cache and checked against its pin, its package/ unpacked as the agents into a staging folder beside its dir (through
// the agents' home: no link followed), its entry imported by the box's Node as the agents, the folder swapped in, and
// only then its pin recorded, which puts it in the harness's render. A recorded pin with its entry in place is kept.

// The bounds of a plugin's tarball, once unpacked.
const (
	pluginEntriesMax = 8192
	pluginBytesMax   = 256 << 20
)

type pluginFile struct {
	rel  string
	dir  bool
	mode fs.FileMode
	data []byte
}

func (e *Extensions) plugins(id string, m *ext.Manifest) error {
	if err := e.mcpFolder(id, m); err != nil {
		return err
	}
	if len(m.AllPlugins()) == 0 {
		return nil
	}
	homeDir := e.B.Agents().Home
	if homeDir == "" {
		return errors.New("cannot install the harness plugins, because the agents' account has no home")
	}
	for _, p := range m.AllPlugins() {
		if err := e.plugin(id, p, homeDir); err != nil {
			return fmt.Errorf("plugin %s: %w", p.Name, err)
		}
	}
	return e.pruneCache(id, m)
}

func (e *Extensions) plugin(id string, p ext.HarnessPlugin, homeDir string) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	if mine := e.B.AdminPlugin(p.Name); mine != "" {
		return fmt.Errorf("your plugin %s (%s, deployed from your admin files) has the same name as an extension's plugin. Rename yours, then run sudo abox config sync again", p.Name, mine)
	}
	// write-ahead: the plugin folder and its configuration file; a pin recorded for another folder is not this one's
	recorded, _ := state[id].Journal.Get(ext.KindPlugin, p.Name)
	if recorded.Data.Dir != p.Dir {
		recorded.Data.SHA256 = ""
	}
	listed := recorded.Data.SHA256 != ""
	recorded.Kind, recorded.Key, recorded.Data.Dir, recorded.Data.Harness = ext.KindPlugin, p.Name, p.Dir, p.Harness
	if err := e.update(id, func(i *ext.Installed) {
		e.put(id, i, recorded)
		if p.Config != nil {
			e.put(id, i, entry(ext.KindPluginConfig, p.Config.Target))
		}
	}); err != nil {
		return err
	}
	home, err := e.B.AgentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	if recorded.Data.SHA256 == p.SHA256 && regularIn(home, p.EntryFile(homeDir)) {
		return nil
	}
	if err := e.pluginRuntime(home, id, p.Plugin, homeDir, listed); err != nil {
		return err
	}
	return e.update(id, func(i *ext.Installed) {
		en, _ := i.Journal.Get(ext.KindPlugin, p.Name)
		en.Kind, en.Key, en.Data.SHA256 = ext.KindPlugin, p.Name, p.SHA256
		e.put(id, i, en)
	})
}

// pluginRuntime brings p's folder to its pinned package/: a folder already holding every file is kept (entry imported
// again); else it is unpacked into a staging folder, imported and swapped in. A swap under a folder the harness already
// lists owes the harness a restart.
func (e *Extensions) pluginRuntime(home *sys.Home, id string, p ext.Plugin, homeDir string, listed bool) error {
	tarball, err := e.pluginTarball(id, p)
	if err != nil {
		return err
	}
	files, err := e.readPluginTarball(tarball)
	if err != nil {
		return fmt.Errorf("%s: %w", p.URL, err)
	}
	dir := ext.InHome(homeDir, p.Dir)
	parent := filepath.Dir(dir)
	if err := apply.EnsureNamespaceDirs(home, homeDir, id, parent); err != nil {
		return err
	}
	stale := "." + filepath.Base(dir) + "."
	if entries, err := home.ReadDir(parent); err == nil {
		for _, en := range entries {
			if n := en.Name(); strings.HasPrefix(n, stale+"new-") || strings.HasPrefix(n, stale+"old-") {
				if err := home.RemoveAll(filepath.Join(parent, n)); err != nil {
					return err
				}
			}
		}
	}
	if holds(home, dir, files) {
		if _, err := e.B.ImportAsAgents(ext.InHome(homeDir, path.Join(p.Dir, p.Entry))); err != nil {
			return err
		}
		e.B.Info("plugin %s: %s already holds its package (sha256 %s)", p.Name, dir, p.SHA256[:12])
		return nil
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	stage := filepath.Join(parent, stale+"new-"+hex.EncodeToString(suffix[:]))
	old := filepath.Join(parent, stale+"old-"+hex.EncodeToString(suffix[:]))
	staged := false
	defer func() {
		if !staged {
			_ = home.RemoveAll(stage)
		}
	}()
	if err := writePluginTree(home, stage, files); err != nil {
		return err
	}
	if _, err := e.B.ImportAsAgents(filepath.Join(stage, filepath.FromSlash(p.Entry))); err != nil {
		return err
	}
	if err := home.SwapIn(stage, dir, old); err != nil {
		return err
	}
	staged = true
	if listed {
		e.B.ServerOwed = true
	}
	e.B.Info("plugin %s: unpacked into %s (sha256 %s)", p.Name, dir, p.SHA256[:12])
	return nil
}

// pluginTarball: p's tarball in the extension's cache (root's, 0700), fetched when missing and checked against its
// pinned sha256; a mismatching download is refused and not kept.
func (e *Extensions) pluginTarball(id string, p ext.Plugin) (string, error) {
	cache := box.ExtensionCache(e.P, id)
	file := filepath.Join(cache, p.SHA256+".tgz")
	if sum, err := fileSHA256(e.S.FS, file); err == nil && sum == p.SHA256 {
		return file, nil
	}
	for _, d := range []string{filepath.Dir(cache), cache} {
		if err := e.B.EnsureRootDir(d, 0o700); err != nil {
			return "", err
		}
	}
	if err := e.fetchPinned("download", p.URL, p.SHA256, file, 0o600); err != nil {
		return "", err
	}
	return file, nil
}

// pruneCache removes the cached tarballs m no longer pins.
func (e *Extensions) pruneCache(id string, m *ext.Manifest) error {
	cache := box.ExtensionCache(e.P, id)
	entries, err := e.S.FS.ReadDir(cache)
	if err != nil {
		return nil
	}
	var keep []string
	for _, p := range m.AllPlugins() {
		keep = append(keep, p.SHA256+".tgz")
	}
	for _, en := range entries {
		if !slices.Contains(keep, en.Name()) {
			if err := e.removePath(filepath.Join(cache, en.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// readPluginTarball reads a gzipped tarball's package/ within the bounds. Links, absolute paths, .., entries outside
// package/ and anything but folders and regular files are refused.
func (e *Extensions) readPluginTarball(file string) ([]pluginFile, error) {
	f, err := e.S.FS.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("not a gzipped tarball: %v", err)
	}
	tr := tar.NewReader(gz)
	var out []pluginFile
	at := map[string]int{}
	total := int64(0)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("not a tarball: %v", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := h.Name
		if strings.HasPrefix(name, "/") || slices.Contains(strings.Split(name, "/"), "..") || strings.ContainsRune(name, 0) {
			return nil, fmt.Errorf("%q: an absolute path or a .. in the tarball is refused", name)
		}
		clean := path.Clean(name)
		rel, inside := strings.CutPrefix(clean, "package/")
		if clean == "package" {
			rel, inside = "", true
		}
		if !inside {
			return nil, fmt.Errorf("%q is outside the tarball's package/", name)
		}
		var item pluginFile
		switch h.Typeflag {
		case tar.TypeDir:
			item = pluginFile{rel: rel, dir: true, mode: 0o755}
		case tar.TypeReg, 0:
			if rel == "" {
				return nil, fmt.Errorf("%q is not a file of the package", name)
			}
			if total += h.Size; h.Size < 0 || total > pluginBytesMax {
				return nil, fmt.Errorf("the package is larger than %d MiB", pluginBytesMax>>20)
			}
			data, err := io.ReadAll(io.LimitReader(tr, h.Size+1))
			if err != nil {
				return nil, fmt.Errorf("%q: %v", name, err)
			}
			if int64(len(data)) != h.Size {
				return nil, fmt.Errorf("%q does not match the size in its header", name)
			}
			mode := fs.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			item = pluginFile{rel: rel, mode: mode, data: data}
		case tar.TypeSymlink, tar.TypeLink:
			return nil, fmt.Errorf("%q is a link: a link in the tarball is refused", name)
		default:
			return nil, fmt.Errorf("%q is neither a file nor a folder: refused", name)
		}
		if item.rel == "" {
			continue
		}
		if i, seen := at[item.rel]; seen {
			out[i] = item
			continue
		}
		if len(out) >= pluginEntriesMax {
			return nil, fmt.Errorf("the package has more than %d entries", pluginEntriesMax)
		}
		at[item.rel] = len(out)
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, errors.New("the tarball has no package/")
	}
	return out, nil
}

// writePluginTree writes the package into stage, a new folder of the agents' home, owned by the agents, no link
// followed.
func writePluginTree(home *sys.Home, stage string, files []pluginFile) error {
	made := map[string]bool{}
	ensure := func(rel string) error {
		cur := stage
		parts := []string{}
		if rel != "." && rel != "" {
			parts = strings.Split(rel, "/")
		}
		for i := -1; i < len(parts); i++ {
			if i >= 0 {
				cur = filepath.Join(cur, parts[i])
			}
			if made[cur] {
				continue
			}
			if err := home.EnsureDir(cur, 0o755); err != nil {
				return err
			}
			made[cur] = true
		}
		return nil
	}
	for _, f := range files {
		if f.dir {
			if err := ensure(f.rel); err != nil {
				return err
			}
			continue
		}
		if err := ensure(path.Dir(f.rel)); err != nil {
			return err
		}
		if err := home.WriteFile(filepath.Join(stage, filepath.FromSlash(f.rel)), f.data, f.mode); err != nil {
			return err
		}
	}
	return nil
}

// holds: dir has every file of the package with its content (an earlier install's folder is adopted; extras stay).
func holds(home *sys.Home, dir string, files []pluginFile) bool {
	if info, err := home.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.rel))
		if f.dir {
			if info, err := home.Lstat(p); err != nil || !info.IsDir() {
				return false
			}
			continue
		}
		data, err := home.ReadRegularLimit(p, int64(len(f.data)))
		if err != nil || !bytes.Equal(data, f.data) {
			return false
		}
	}
	return true
}

func regularIn(home *sys.Home, file string) bool {
	info, err := home.Lstat(file)
	return err == nil && info.Mode().IsRegular()
}

// movedPlugins removes the folders and configuration files prev gave m's plugins that m moved (a dropped plugin is
// drop's).
func (e *Extensions) movedPlugins(prev, m *ext.Manifest) error {
	if len(prev.AllPlugins()) == 0 {
		return nil
	}
	used := m.PluginPaths()
	var stale []string
	for _, old := range prev.AllPlugins() {
		if m.Plugin(old.Name) == nil {
			continue
		}
		for _, p := range old.Paths() {
			if !slices.Contains(used, p) {
				stale = append(stale, p)
			}
		}
	}
	if len(stale) == 0 {
		return nil
	}
	homeDir := e.B.Agents().Home
	if homeDir == "" {
		return nil
	}
	home, err := e.B.AgentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, p := range stale {
		if err := home.RemoveAll(ext.InHome(homeDir, p)); err != nil {
			return err
		}
	}
	return nil
}

// missingPlugins: the record's plugins whose entry is gone.
func (e *Extensions) missingPlugins(id string, inst ext.Installed) []string {
	var out []string
	m := ext.RecordedOr(inst, e.Cat[id])
	for _, name := range inst.PluginNames() {
		if p := m.Plugin(name); p != nil && e.B.Agents().Home != "" && !exists(e.S.FS, p.EntryFile(e.B.Agents().Home)) {
			out = append(out, "harness "+ext.PluginPiece(name))
		}
	}
	return out
}
