package ext

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// A harness's plugins: a pinned npm tarball the engine fetches, unpacks as the agents into ~/.ID/… and imports with the
// box's Node; the render request lists the folder once the record holds its pin. No npm runs on the box: the tarball is
// the whole package.

type Plugin struct {
	Name   string        `json:"name" schema:"required"`
	URL    string        `json:"url" schema:"required"`
	SHA256 string        `json:"sha256" schema:"required"`
	Dir    string        `json:"dir" schema:"required"`
	Entry  string        `json:"entry" schema:"required"`
	Config *PluginConfig `json:"config,omitempty"`
	// Hooks and MCPServers: wiring for a harness running it as commands
	Hooks      map[string][]PluginHook `json:"hooks,omitempty"`
	MCPServers map[string]PluginMCP    `json:"mcp_servers,omitempty"`
}

// PluginConfig: the plugin's configuration file, written at every render from Source (tree JSON) or Content (manifest
// JSON), {{options.…}} filled, enabled repositories' trees under Trees, the project folders' names under Folders.
type PluginConfig struct {
	Source  string          `json:"source,omitempty"`
	Content json.RawMessage `json:"content,omitempty"`
	Target  string          `json:"target" schema:"required"`
	Trees   string          `json:"trees,omitempty"`
	Folders *PluginFolders  `json:"folders,omitempty"`
}

// PluginFolders: the key set to the project folders' map (each project slot's root and each member's folder in it, an
// absolute path, to a name) and the name's form, its {name} filled with project.NAME for a slot's root and with the
// member's clone folder (OWNER__REPO) for a member's folder.
type PluginFolders struct {
	Key  string `json:"key" schema:"required"`
	Name string `json:"name" schema:"required"`
}

// FolderName: the placeholder a PluginFolders name fills.
const FolderName = "{name}"

// NameOf: the name of folder name (project.NAME or OWNER__REPO).
func (p PluginFolders) NameOf(name string) string {
	return strings.ReplaceAll(p.Name, FolderName, name)
}

// PluginConfigData: c's JSON, from content or source.
func (m *Manifest) PluginConfigData(c *PluginConfig, read func(string) ([]byte, error)) ([]byte, error) {
	if c.Content != nil {
		return c.Content, nil
	}
	return read(filepath.Join(m.Dir, filepath.FromSlash(c.Source)))
}

const PluginConfigMax = 1 << 20

var (
	// namespacePattern: a path in the extension's own ~/.ID/… (Check holds the id).
	namespacePattern = regexp.MustCompile(`^~/\.[a-z][a-z0-9-]{1,31}/`)
	// pluginPathPattern: a plain relative path.
	pluginPathPattern  = regexp.MustCompile(`^[A-Za-z0-9._@+-]+(/[A-Za-z0-9._@+-]+)*$`)
	pluginEntryPattern = regexp.MustCompile(`^[A-Za-z0-9._@+-]+(/[A-Za-z0-9._@+-]+)*\.m?js$`)
	pluginSourcePat    = regexp.MustCompile(`\.json$`)
	jsonKeyPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	// folderNamePattern: a name's form, {name} once, among letters, digits and . _ : -
	folderNamePattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,64}\{name\}[A-Za-z0-9._:-]{0,64}$`)
)

const pluginPiece = "plugin "

// PluginPiece: a plugin's harness piece in a record and the plan: "plugin NAME".
func PluginPiece(name string) string { return pluginPiece + name }

// PluginOfPiece: the plugin a record piece names.
func PluginOfPiece(piece string) (string, bool) { return strings.CutPrefix(piece, pluginPiece) }

// Namespace: extension id's own folder in the agents' home; no other extension declares anything in it.
func Namespace(id string) string { return "~/." + id }

// PluginNames: the record's plugins.
func (i Installed) PluginNames() []string {
	var out []string
	for _, l := range i.All().Harness {
		for _, p := range l {
			if name, ok := PluginOfPiece(p); ok {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// RecordedPlugin: a recorded plugin, with its runtime's folder.
type RecordedPlugin struct{ ID, Name, Dir string }

// Plugins: every recorded plugin with a swapped-in runtime, by name.
func (s State) Plugins() []RecordedPlugin {
	var out []RecordedPlugin
	for _, id := range s.IDs() {
		for _, name := range s[id].PluginNames() {
			e, _ := s[id].Journal.Get(KindPlugin, name)
			out = append(out, RecordedPlugin{id, name, e.Data.Dir})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Plugin: m's plugin name, for whichever harness.
func (m *Manifest) Plugin(name string) *Plugin {
	for _, p := range m.AllPlugins() {
		if p.Name == name {
			return &p.Plugin
		}
	}
	return nil
}

// InHome: a manifest's ~/REL under the agents' home.
func InHome(home, t string) string {
	return filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(t, "~/")))
}

// EntryFile: the unpacked entry abox imports as the agents.
func (p Plugin) EntryFile(home string) string { return InHome(home, path.Join(p.Dir, p.Entry)) }

func inNamespace(id, t string) error {
	ns := Namespace(id)
	rel, ok := strings.CutPrefix(t, ns+"/")
	if !ok || !cleanRelative(rel) || !pluginPathPattern.MatchString(rel) {
		return fmt.Errorf("%q must be a plain path in the extension's folder of the agents' home, %s/…", t, ns)
	}
	return nil
}

func (m *Manifest) homePaths() []string {
	var out []string
	for _, f := range m.Files {
		if strings.HasPrefix(f.Target, "~/") {
			out = append(out, f.Target)
		}
	}
	if d := m.Data; d != nil {
		for _, dir := range d.Dirs {
			if strings.HasPrefix(dir, "~/") {
				out = append(out, dir)
			}
		}
	}
	if a := m.Agents; a != nil {
		for _, dir := range a.Dirs {
			out = append(out, "~/"+dir)
		}
		for _, dir := range a.Path {
			if strings.HasPrefix(dir, "~/") {
				out = append(out, dir)
			}
		}
	}
	return out
}

// Paths: the plugin's folder and configuration file (~/…).
func (p Plugin) Paths() []string {
	if p.Config == nil {
		return []string{p.Dir}
	}
	return []string{p.Dir, p.Config.Target}
}

// PluginPaths: all plugins' folders and configuration files.
func (m *Manifest) PluginPaths() []string {
	var out []string
	for _, p := range m.AllPlugins() {
		out = append(out, p.Paths()...)
	}
	return out
}

func (m *Manifest) checkPlugins(p *problems, has Payload) {
	plugins := m.AllPlugins()
	if len(plugins) == 0 {
		return
	}
	if ns := Namespace(m.ID); agentsOwn(ns) {
		p.add("harness.%s.plugins: %s, the extension's folder in the agents' home, is abox's own. Choose another id", plugins[0].Harness, ns)
	}
	names := map[string]bool{}
	for _, pl := range plugins {
		at := pl.At
		switch {
		case !box.PieceName.MatchString(pl.Name):
			p.add("%s.name %q is not a plugin name (lowercase letters, digits and dashes, 64 at most)", at, pl.Name)
		case pl.Name != m.ID && !strings.HasPrefix(pl.Name, m.ID+"-"):
			p.add("%s.name %q is not named after the extension (%s or %s-NAME)", at, pl.Name, m.ID, m.ID)
		case slices.Contains(box.AboxPlugins, pl.Name):
			p.add("%s.name %q is abox's own plugin", at, pl.Name)
		case names[pl.Name]:
			p.add("%s.name %q is given twice", at, pl.Name)
		}
		names[pl.Name] = true
		if !downloadPattern.MatchString(pl.URL) {
			p.add("%s.url must be an https URL", at)
		}
		if !sha256Pattern.MatchString(pl.SHA256) {
			p.add("%s.sha256 must be 64 lowercase hex digits", at)
		}
		if err := inNamespace(m.ID, pl.Dir); err != nil {
			p.add("%s.dir: %v", at, err)
		}
		if !cleanRelative(pl.Entry) || !pluginEntryPattern.MatchString(pl.Entry) {
			p.add("%s.entry %q must be a .js or .mjs file of the package, a plain relative path", at, pl.Entry)
		}
		m.checkPluginWiring(p, pl)
		if c := pl.Config; c != nil {
			switch {
			case (c.Source != "") == (c.Content != nil):
				p.add("%s.config: give content or source, one of them", at)
			case c.Content != nil:
			case !pluginSourcePat.MatchString(c.Source):
				p.add("%s.config.source %q must be a .json file", at, c.Source)
			default:
				m.checkPayload(p, at+".config.source", c.Source, has)
			}
			if err := inNamespace(m.ID, c.Target); err != nil {
				p.add("%s.config.target: %v", at, err)
			}
			if c.Trees != "" && !jsonKeyPattern.MatchString(c.Trees) {
				p.add("%s.config.trees %q is not a key name (letters, digits and _, a letter first, 64 at most)", at, c.Trees)
			}
			if pr := c.Folders; pr != nil {
				if !jsonKeyPattern.MatchString(pr.Key) {
					p.add("%s.config.folders.key %q is not a key name (letters, digits and _, a letter first, 64 at most)", at, pr.Key)
				} else if pr.Key == c.Trees {
					p.add("%s.config.folders.key %q is also config.trees: give each its own key", at, pr.Key)
				}
				if !folderNamePattern.MatchString(pr.Name) {
					p.add("%s.config.folders.name %q must hold {name} once, with letters, digits, '.', '_', ':' and '-' around it", at, pr.Name)
				}
			}
		}
	}
	// a plugin's folder is replaced whole: nothing else the extension declares is in or around it
	others := m.homePaths()
	for i, pl := range plugins {
		for _, o := range others {
			if overlaps(pl.Dir, o) {
				p.add("%s.dir %q overlaps %q, and abox replaces a plugin's folder whole", pl.At, pl.Dir, o)
			}
		}
		for j, other := range plugins {
			if j > i && overlaps(pl.Dir, other.Dir) {
				p.add("%s.dir %q overlaps %s's %q", pl.At, pl.Dir, other.At, other.Dir)
			}
			if c := other.Config; c != nil && overlaps(pl.Dir, c.Target) {
				p.add("%s.config.target %q is in %s's folder %q", other.At, c.Target, pl.At, pl.Dir)
			}
		}
		if c := pl.Config; c != nil {
			for _, o := range others {
				if overlaps(c.Target, o) {
					p.add("%s.config.target %q overlaps %q", pl.At, c.Target, o)
				}
			}
		}
	}
}

// checkPluginConfigs: each configuration source is a JSON object whose placeholders name the extension's options.
func (m *Manifest) checkPluginConfigs(r Reader) []string {
	p := problems{prefix: m.ID}
	for _, pl := range m.AllPlugins() {
		c := pl.Config
		if c == nil {
			continue
		}
		at, shown := pl.At+".config.source", c.Source
		if c.Content != nil {
			at, shown = pl.At+".config", "content"
		}
		data, err := m.PluginConfigData(c, r.ReadFile)
		switch {
		case err != nil:
			p.add("%s: cannot read %s: %v", at, shown, err)
			continue
		case len(data) > PluginConfigMax:
			p.add("%s: %s is larger than %d KiB", at, shown, PluginConfigMax>>10)
			continue
		}
		doc, err := box.ParseDoc(data)
		if _, isObject := doc.(*box.Object); err != nil || !isObject {
			p.add("%s: %s is not a JSON object", at, shown)
			continue
		}
		_ = walkStrings(doc, func(s string) (string, error) {
			for _, ph := range placeholderRe.FindAllStringSubmatch(s, -1) {
				name, ok := strings.CutPrefix(ph[1], "options.")
				if _, found := lookupOption(m.Options, name); !ok || !found {
					p.add("%s: %s: {{%s}} is not one of the extension's options (only {{options.NAME}} fills it)", at, shown, ph[1])
				}
			}
			return s, nil
		})
	}
	return p.list
}

func walkStrings(v any, fn func(string) (string, error)) error {
	switch x := v.(type) {
	case *box.Object:
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			if s, ok := val.(string); ok {
				filled, err := fn(s)
				if err != nil {
					return err
				}
				x.Set(k, filled)
				continue
			}
			if err := walkStrings(val, fn); err != nil {
				return err
			}
		}
	case []any:
		for i, e := range x {
			if s, ok := e.(string); ok {
				filled, err := fn(s)
				if err != nil {
					return err
				}
				x[i] = filled
				continue
			}
			if err := walkStrings(e, fn); err != nil {
				return err
			}
		}
	}
	return nil
}
