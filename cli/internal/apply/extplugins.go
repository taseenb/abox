package apply

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The extensions' harness plugins, the box's side: importing each entry as the agents and listing the swapped-in
// runtimes' folders for the render (which writes their configuration files). The records name the plugins (no name
// constant); the admin files' reserved names follow them. The engine fetches, unpacks and swaps in each runtime.

// RenderedPlugins lists, by name, the agents' home folders of recorded plugins (runtime swapped in, pin recorded): what
// the harness's configuration lists. None without an agents' home.
func (b *Harness) RenderedPlugins() []string {
	home := b.Agents().Home
	if home == "" {
		return nil
	}
	var out []string
	for _, p := range b.ExtensionPlugins() {
		if p.Dir != "" {
			out = append(out, ext.InHome(home, p.Dir))
		}
	}
	return out
}

// PluginImportTimeout bounds an import of a plugin as the agents.
const PluginImportTimeout = 60 * time.Second

// pluginImport: the file is the script's argument, never its text.
const pluginImport = `const { pathToFileURL } = await import("node:url"); ` +
	`const m = await import(pathToFileURL(process.argv[1]).href); ` +
	`if (!m.default) { console.error("it has no default export"); process.exit(1) } ` +
	`console.log(typeof m.default.id === "string" ? m.default.id : "")`

// ImportAsAgents imports file with the box's Node as the agents' account, never root (the import runs the plugin's
// code), within PluginImportTimeout, in ImportGroup behind ImportWall: the id its default export gives, or why it
// failed with Node's last words.
func (b *Harness) ImportAsAgents(file string) (string, error) {
	var out, said bytes.Buffer
	res, err := b.AsAgentsWalled(PluginImportTimeout, b.ImportGroup(file), func() []string { return b.ImportWall(file) }, &out, &said,
		ext.NodeBin(b.P.Tree), "--input-type=module", "-e", pluginImport, file)
	switch {
	case err != nil:
		return "", fmt.Errorf("could not import %s as the agents: %w", file, err)
	case !res.OK():
		why := lastLines(said.String(), 3)
		if why != "" {
			why = ": " + why
		}
		return "", fmt.Errorf("%s does not import as the agents (exit %d)%s", file, res.ExitCode, why)
	}
	return lastLines(out.String(), 1), nil
}

// ImportWall: the sandbox lines a plugin import runs behind: the wall of the harness whose own folder
// holds file, its plugin's (the other harnesses' own files and /run folders), else, for a plugin staged outside any
// harness's folder, every harness's (HarnessWall); an empty /run/credentials either way (an import loads no credential).
func (b *Box) ImportWall(file string) []string {
	cat, id, ok := b.importHarness(file)
	if !ok {
		return box.CredentialsWall(b.P.Root, "")
	}
	home := b.Agents().Home
	hidden := append(ext.HomePaths(home, cat.HiddenFrom(id)), cat.HiddenRun(b.P.Root, id)...)
	var out []string
	for _, h := range hidden {
		out = append(out, "InaccessiblePaths=-"+h)
	}
	return append(out, box.CredentialsWall(b.P.Root, "")...)
}

// ImportGroup: the primary group a plugin import runs in: the group of the harness whose own folder holds
// file, as its unit runs (ext.HarnessGroup), else "" (the agents'). So the import shares that harness's uid and gid:
// while the harness's unit runs, the import sees its processes (ProtectProc=invisible hides only another uid's or
// gid's), reads their /proc/PID/environ, and through /proc/PID/root reaches the unit's credentials folder.
// The trust is the harness's own, not an escalation: its unit loads the same plugin.
func (b *Box) ImportGroup(file string) string {
	if _, id, _ := b.importHarness(file); id != "" {
		return ext.HarnessGroup(id)
	}
	return ""
}

// importHarness: the release's catalog and the harness whose own folder in the agents' home holds file
// (innermostHarness; "" none); ok false with no catalog or no agents' home.
func (b *Box) importHarness(file string) (ext.Catalog, string, bool) {
	home := b.Agents().Home
	if _, err := b.S.FS.Lstat(CatalogDir(b.P.Tree)); err != nil || home == "" {
		return ext.Catalog{}, "", false
	}
	cat, _ := Catalog(b.S.FS, b.P.Tree, b.P)
	homes := map[string][]string{}
	for _, h := range cat.Harnesses() {
		homes[h] = ext.HomePaths(home, cat.HarnessHome(h))
	}
	return cat, innermostHarness(file, homes), true
}

// innermostHarness: the harness whose folder (homes, by id) holds file most closely, the longest that holds it (a
// harness's home inside another's is its own, whichever id sorts last); "" none.
func innermostHarness(file string, homes map[string][]string) string {
	id, longest := "", -1
	for _, h := range slices.Sorted(maps.Keys(homes)) {
		for _, p := range homes[h] {
			if (file == p || strings.HasPrefix(file, p+"/")) && len(p) > longest {
				id, longest = h, len(p)
			}
		}
	}
	return id
}

// lastLines: a program's last n non-empty lines, terminal-safe, joined by " | ", at most 300 bytes.
func lastLines(text string, n int) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(render.Line(l)); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, " | ")
	if len(out) > 300 {
		out = "…" + strings.ToValidUTF8(out[len(out)-300:], "")
	}
	return out
}

// AdminPlugin is the deployed admin tree's plugin file named name ("" for none): an extension's plugin may not take an
// admin's name.
func (b *Harness) AdminPlugin(name string) string {
	set, adm := b.deployedAdmin(), b.harnessAdmin()
	for _, f := range set.Files() {
		if adm == nil {
			break
		}
		if kind, n, ok := adm.Piece(f.Path); ok && kind == "plugin" && n == name {
			return filepath.Join(set.Root, filepath.FromSlash(f.Path))
		}
	}
	return ""
}

// ExtensionPlugin is a plugin an extension's record holds: name, extension id and runtime folder (~/.ID/…).
type ExtensionPlugin struct{ Name, Ext, Dir string }

// ExtensionPlugins returns the recorded plugins by name.
func (b *Harness) ExtensionPlugins() []ExtensionPlugin {
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil
	}
	var out []ExtensionPlugin
	for _, p := range state.Plugins() {
		out = append(out, ExtensionPlugin{Name: p.Name, Ext: p.ID, Dir: p.Dir})
	}
	return out
}

// EnsureNamespaceDirs makes the folders from ~/.ID down to dir, the agents' 0700; a link on the way is refused.
func EnsureNamespaceDirs(home *sys.Home, homeDir, id, dir string) error {
	top := ext.InHome(homeDir, ext.Namespace(id))
	rel, err := filepath.Rel(top, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("%s is not in %s", dir, top)
	}
	cur := top
	if err := home.EnsureDir(cur, 0o700); err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if err := home.EnsureDir(cur, 0o700); err != nil {
			return err
		}
	}
	return nil
}
