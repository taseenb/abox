package apply

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/skills"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The harness's render: the core resolves what it owns (deployed configuration, admin tree, prompt overrides, recorded
// plugins and their configurations, enabled repositories' trees, paths) into one harness-neutral request; the harness's
// `render` export answers its whole configuration (HarnessRender); the core writes it (harnessfiles.go). A harness with
// no render export has nothing written by the core.

type harnessRenderRequest struct {
	Tree          string                `json:"tree"`
	Config        string                `json:"config"`
	Overrides     map[string]string     `json:"overrides"`
	Paths         harnessRenderPaths    `json:"paths"`
	Admin         *AdminTree            `json:"admin,omitempty"`
	Plugins       []harnessPlugin       `json:"plugins"`
	PluginConfigs []harnessPluginConfig `json:"plugin_configs"`
	RepoTrees     []string              `json:"repo_trees"`
	// ProjectTrees: the projects' slot roots and member folders (box.Config.ProjectTrees), left out without a project
	ProjectTrees []box.ProjectTree `json:"project_trees,omitempty"`
	// MCPServers: the configured extensions' agents.mcp_servers by name (extmcp.go)
	MCPServers []harnessMCPServer `json:"mcp_servers"`
	// ProviderKeys: the provider keys' variables in the harness's environment, which a harness unsets for the code an
	// extension gives it to start (a plugin's MCP server and hooks), as the core does for agents.mcp_servers
	ProviderKeys []string `json:"provider_keys,omitempty"`
}

type harnessRenderPaths struct {
	ConfigDir    string `json:"config_dir"`
	AdminDir     string `json:"admin_dir"`
	SkillsDir    string `json:"skills_dir"`
	AgentsHome   string `json:"agents_home"`
	Workspace    string `json:"workspace"`
	RepoEnvDir   string `json:"repo_env_dir"`
	ProxyEnvFile string `json:"proxy_env_file"`
	// ProviderEnvFile: the core's provider-env (box.ProviderEnvFile), which the harness's plugins may read
	ProviderEnvFile string `json:"provider_env_file"`
	// SessionWork: the person's session folders (~abox-dev/work), where a session's commands get a repository's values
	SessionWork string `json:"session_work"`
	// Node: the box's Node, which runs a plugin's hooks and MCP servers (ext.PluginHook)
	Node string `json:"node"`
}

// harnessPlugin: a recorded plugin given to the harness: name, folder (~/.ID/…), extension, and its hooks and MCP
// servers for a harness that runs them as commands.
type harnessPlugin struct {
	Name       string                      `json:"name"`
	Dir        string                      `json:"dir"`
	Ext        string                      `json:"ext"`
	Hooks      map[string][]ext.PluginHook `json:"hooks,omitempty"`
	MCPServers map[string]ext.PluginMCP    `json:"mcp_servers,omitempty"`
}

// harnessPluginConfig: an extension's plugin configuration for the harness (JSON object text), its target in the
// agents' home, its trees' key, its project folders' key and name form, and the extension's resolved options.
type harnessPluginConfig struct {
	Ext     string             `json:"ext"`
	Name    string             `json:"name"`
	Target  string             `json:"target"`
	Content string             `json:"content"`
	Trees   string             `json:"trees,omitempty"`
	Folders *ext.PluginFolders `json:"folders,omitempty"`
	Options map[string]any     `json:"options"`
}

// harnessOf: the configuration's harness: its installed record (ext.ActiveHarness), else the release manifest of the
// one it names; nil when none.
func (b *Box) harnessOf(cfg *box.Config, cat ext.Catalog) *ext.Manifest {
	in, _ := box.LoadInstance(b.S.FS, b.P.Instance)
	if m := ext.ActiveHarness(in, cfg.Harness); m != nil && (m.ID == cfg.Harness || cfg.Extension(cfg.Harness) == nil) {
		return m
	}
	if ext.IsHarness(cat[cfg.Harness]) {
		return cat[cfg.Harness]
	}
	return nil
}

// harnessRendered: a render's harness id ("" without render) and unit, its answer, the home files it may write, and the
// provider-env warnings.
type harnessRendered struct {
	ID, Unit string
	R        HarnessRender
	Targets  map[string]string
	Warnings []string
	// MCP: the agents' MCP servers' folders the write places (extmcp.go)
	MCP []mcpPlacement
	// Others: the configuration's other harnesses' renders (otherHarnessesOf), each for its own folder; Err: such a
	// render's failure (the default's fails the whole render)
	Others []harnessRendered
	Err    error
}

// harnessRender renders the configuration at source with the admin tree set (nil: the deployed copy).
func (b *Harness) harnessRender(source string, set *AdminSet) (harnessRendered, error) {
	text, err := b.S.FS.ReadFile(source)
	if err != nil {
		return harnessRendered{}, fmt.Errorf("cannot read %s", source)
	}
	return b.harnessRenderOf(source, text, set, nil)
}

// harnessRenderOf renders the configuration text with the admin tree and prompts (nil: the deployed copies), then its
// other harnesses (Others).
func (b *Harness) harnessRenderOf(source string, text []byte, set *AdminSet, prompts *box.PromptSet) (harnessRendered, error) {
	if set == nil {
		set = b.deployedAdmin()
	}
	src, m, err := b.renderSourceOf(source, text, prompts)
	if err != nil {
		return harnessRendered{}, err
	}
	tree, dir := b.adminFor(m, set)
	h, err := b.renderHarness(src, m, tree, dir)
	if err != nil {
		return h, err
	}
	h.Others = b.otherRenders(src, m, set)
	h.mergeShared()
	return h, nil
}

func (b *Harness) renderFileWith(source string, admin *AdminTree) (harnessRendered, error) {
	text, err := b.S.FS.ReadFile(source)
	if err != nil {
		return harnessRendered{}, fmt.Errorf("cannot read %s", source)
	}
	return b.harnessRenderWith(source, text, admin, nil)
}

// harnessManifest: cfg's harness and the catalog, nil when none. A broken catalog with no harness found is an error,
// not "no harness".
func (b *Box) harnessManifest(cfg *box.Config) (*ext.Manifest, ext.Catalog, error) {
	cat, problems := Catalog(b.S.FS, b.Src, b.P)
	m := b.harnessOf(cfg, cat)
	if m == nil && len(problems) > 0 {
		return nil, cat, fmt.Errorf("the extensions' catalog: %s", strings.Join(problems, "; "))
	}
	return m, cat, nil
}

// harnessRenderWith renders the harness that keeps the box's admin tree (adminHarness; the default when the
// configuration does not hold it) alone with the admin tree in its request (nil for none).
func (b *Harness) harnessRenderWith(source string, text []byte, admin *AdminTree, prompts *box.PromptSet) (harnessRendered, error) {
	src, m, err := b.renderSourceOf(source, text, prompts)
	if err != nil {
		return harnessRendered{}, err
	}
	if o := b.adminHarness(); o != nil && m != nil && o.ID != m.ID && src.cfg.Extension(o.ID) != nil {
		m = o
	}
	return b.renderHarness(src, m, admin, b.AdminDeployed())
}

// renderSource: what every harness's render of one configuration shares.
type renderSource struct {
	path    string
	text    []byte
	cfg     *box.Config
	cat     ext.Catalog
	prompts *box.PromptSet
}

// renderSourceOf reads the configuration text and its default harness (nil: none).
func (b *Harness) renderSourceOf(source string, text []byte, prompts *box.PromptSet) (renderSource, *ext.Manifest, error) {
	doc, err := box.ParseDoc(text)
	if err != nil {
		return renderSource{}, nil, fmt.Errorf("%s: invalid JSON", source)
	}
	cfg := box.ConfigFrom(doc)
	m, cat, err := b.harnessManifest(cfg)
	return renderSource{path: source, text: text, cfg: cfg, cat: cat, prompts: prompts}, m, err
}

// renderHarness asks harness m's render of the configuration with the admin tree (nil for none) deployed at adminDir;
// nothing without m or its render export.
func (b *Harness) renderHarness(src renderSource, m *ext.Manifest, admin *AdminTree, adminDir string) (harnessRendered, error) {
	var out harnessRendered
	if m == nil {
		return out, nil
	}
	if renders, err := b.harnessExports(m.ID, "render"); err != nil || !renders {
		return out, err
	}
	out.ID, out.Unit = m.ID, ext.HarnessUnit(m)
	// a dependency's problem is the configuration check's (the render goes on); no desired set at all is an error
	desired, problems := ext.DesiredOf(src.cat, src.cfg)
	if desired == nil && len(problems) > 0 {
		return out, fmt.Errorf("%s: %s", src.path, strings.Join(problems, "; "))
	}
	req, warnings, err := b.harnessRequest(m.ID, src, desired, admin, adminDir, &out.MCP)
	if err != nil {
		return out, err
	}
	out.Warnings = warnings
	raw, err := b.callExport(b.ctx(), hostcall.Call{Ext: m.ID, Export: "render", Request: req, Key: b.renderInputs()})
	if err != nil {
		return out, fmt.Errorf("the %s harness's render: %w", m.ID, err)
	}
	if out.R, err = ParseHarnessRender(raw); err != nil {
		return out, err
	}
	out.Targets = homeTargets(src.cat, desired, m.ID)
	return out, nil
}

func (b *Harness) harnessRequest(id string, src renderSource, desired ext.Desired, admin *AdminTree, adminDir string, mcp *[]mcpPlacement) ([]byte, []string, error) {
	agents := b.Agents()
	cfg, cat, prompts := src.cfg, src.cat, src.prompts
	req := harnessRenderRequest{
		Tree:   b.Src,
		Admin:  admin,
		Config: string(src.text),
		Paths: harnessRenderPaths{ConfigDir: HarnessConfigDir(b.P, id), AdminDir: adminDir, SkillsDir: skills.Dir(agents),
			AgentsHome: agents.Home, Workspace: agents.Workspace(), RepoEnvDir: box.RepoEnvDir(b.P), ProxyEnvFile: box.ProxyEnvFile(b.P),
			ProviderEnvFile: providerEnvFileOf(b.P, id, cfg.Harness), SessionWork: b.Dev().Work(), Node: ext.NodeBin(b.P.Tree)},
		Overrides: map[string]string{}, Plugins: []harnessPlugin{}, PluginConfigs: []harnessPluginConfig{}, RepoTrees: []string{},
	}
	if prompts == nil {
		prompts = b.DeployedPrompts()
	}
	for name, body := range prompts.Overrides {
		if role, ok := strings.CutPrefix(name, box.PromptAgent+"/"); ok {
			req.Overrides[role] = string(body)
		}
	}
	// the provider keys of this harness's own models
	keyLines, warnings := box.EnvBody(cfg.ForHarness(id), b.catalogOf(id), b.Keys())
	// a runtime swapped in (its pin recorded) that the extension gives this harness (another harness's never)
	for _, p := range b.ExtensionPlugins() {
		if pl := harnessBlockPlugin(cat[p.Ext], id, p.Name); p.Dir != "" && pl != nil {
			req.Plugins = append(req.Plugins, harnessPlugin{Name: p.Name, Dir: p.Dir, Ext: p.Ext, Hooks: pl.Hooks, MCPServers: pl.MCPServers})
		}
	}
	ids := make([]string, 0, len(desired))
	for eid := range desired {
		ids = append(ids, eid)
	}
	sort.Strings(ids)
	for _, eid := range ids {
		m := cat[eid]
		if m == nil || m.Harness[id] == nil {
			continue
		}
		for _, p := range m.Harness[id].Plugins {
			if p.Config == nil {
				continue
			}
			data, err := m.PluginConfigData(p.Config, func(file string) ([]byte, error) { return b.S.FS.ReadFileLimit(file, ext.PluginConfigMax) })
			if err != nil {
				return nil, nil, fmt.Errorf("extension %s: could not read the configuration %s of plugin %s: %w", eid, p.Config.Source, p.Name, err)
			}
			options := desired[eid]
			if options == nil {
				options = map[string]any{}
			}
			req.PluginConfigs = append(req.PluginConfigs, harnessPluginConfig{Ext: eid, Name: p.Name, Target: p.Config.Target,
				Content: string(data), Trees: p.Config.Trees, Folders: p.Config.Folders, Options: options})
		}
	}
	for _, r := range cfg.Repos {
		if r.Enabled() {
			req.RepoTrees = append(req.RepoTrees, b.agentsTree(r.Slug))
		}
	}
	renames, err := box.ReadProjectRenames(b.S.FS.ReadFile, b.P)
	if err != nil {
		return nil, nil, err
	}
	req.ProjectTrees = cfg.ProjectTrees(agents.Workspace(), renames)
	req.ProviderKeys = keyNames(keyLines)
	if req.MCPServers, *mcp, err = b.mcpServers(cat, desired, req.ProviderKeys); err != nil {
		return nil, nil, err
	}
	data, err := json.Marshal(req)
	return data, warnings, err
}

func harnessBlockPlugin(m *ext.Manifest, id, name string) *ext.Plugin {
	for i, p := range m.HarnessPlugins(id) {
		if p.Name == name {
			return &m.HarnessPlugins(id)[i]
		}
	}
	return nil
}

// PlanHarness is the plan's harness section: the harness named, its render's effect on its config folder (State), its
// lines, the changed files' diffs (at most planDiffMax lines, More the rest) and its problems.
type PlanHarness struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	Dir      string   `json:"dir"`
	Lines    []string `json:"lines"`
	Diff     []string `json:"diff"`
	More     int      `json:"more"`
	Problems []string `json:"problems"`

	files HarnessFiles
	r     HarnessRender
}

// The plan's harness states.
const (
	HarnessNew       = "new"
	HarnessUnchanged = "unchanged"
	HarnessChanged   = "changed"
	HarnessInvalid   = "invalid"
)

// Touches reports whether the render changes rel in the config folder ("." the folder: any file).
func (p PlanHarness) Touches(rel string) bool {
	for _, l := range [][]string{p.files.Added, p.files.Changed, p.files.Removed} {
		for _, f := range l {
			if f == rel || strings.HasPrefix(f, rel+"/") || rel == "." && !strings.HasPrefix(f, "~/") {
				return true
			}
		}
	}
	return false
}

func (b *Config) harnessPlan(h harnessRendered) PlanHarness {
	id, r := h.ID, h.R
	p := PlanHarness{ID: id}
	if h.Err != nil {
		p.State, p.Problems = HarnessInvalid, []string{h.Err.Error()}
		return p
	}
	if id == "" {
		return p
	}
	p.Dir = HarnessConfigDir(b.P, id)
	f, err := b.PlanHarnessFiles(p.Dir, r, h.Targets)
	if err != nil {
		p.State, p.Problems = HarnessInvalid, strings.Split(err.Error(), "\n  ")
		return p
	}
	p.files, p.r, p.Lines = f, r, f.Lines()
	switch {
	case !b.isDir(p.Dir):
		p.State = HarnessNew
		return p
	case !f.Differs():
		p.State = HarnessUnchanged
		return p
	}
	p.State = HarnessChanged
	var lines []string
	for _, rel := range f.Changed {
		if strings.HasPrefix(rel, "~/") {
			continue // a plugin's configuration may hold an option's value: never shown
		}
		dest := filepath.Join(p.Dir, rel)
		old, _ := b.S.FS.ReadFile(dest)
		lines = append(lines, UnifiedDiff(dest, dest+" (rendered)", strings.Split(strings.TrimSuffix(string(old), "\n"), "\n"),
			strings.Split(strings.TrimSuffix(r.Files[rel], "\n"), "\n"))...)
	}
	if len(lines) > planDiffMax {
		p.More = len(lines) - planDiffMax
		lines = lines[:planDiffMax]
	}
	p.Diff = lines
	return p
}

func (b *Config) printHarnessPlan(h PlanHarness) {
	if h.ID == "" && h.State == "" {
		return
	}
	name := h.ID
	if name == "" {
		name = "the harness"
	}
	switch h.State {
	case HarnessInvalid:
		for _, l := range h.Problems {
			b.Warn("%s's configuration would not render: %s", name, l)
		}
		return
	case HarnessUnchanged:
		b.Info("%s's configuration is unchanged", name)
		return
	}
	b.Info("%s's configuration would change (%s):", name, h.Dir)
	out := sys.DetailsOf(b.S.Out)
	for _, l := range h.Lines {
		fmt.Fprintf(out, "    %s\n", l)
	}
	for _, l := range h.Diff {
		fmt.Fprintf(out, "    %s\n", l)
	}
	if h.More > 0 {
		fmt.Fprintf(out, "    ... (%d more lines)\n", h.More)
	}
}

// HarnessOfSource: the harness the configuration at source runs ("" when none) and whether it has a render export.
// Nothing is rendered; an unreadable catalog or entry is an error.
func (b *Harness) HarnessOfSource(source string) (string, bool, error) {
	text, err := b.S.FS.ReadFile(source)
	if err != nil {
		return "", false, err
	}
	doc, err := box.ParseDoc(text)
	if err != nil {
		return "", false, fmt.Errorf("%s: invalid JSON", source)
	}
	m, _, err := b.harnessManifest(box.ConfigFrom(doc))
	if err != nil || m == nil {
		return "", false, err
	}
	renders, err := b.harnessExports(m.ID, "render")
	return m.ID, renders, err
}

// CheckRender renders the configuration at source and checks it as the apply does (the harness's smoke, without the
// binary's load): its problems, nil when it passes.
func (b *Harness) CheckRender(source string) ([]string, error) {
	h, err := b.harnessRender(source, nil)
	if err != nil {
		return []string{err.Error()}, nil
	}
	var out []string
	for _, r := range h.all() {
		problems := []string{fmt.Sprint(r.Err)}
		if r.Err == nil {
			problems = b.checkRendered(r.ID, r.R)
		}
		for _, l := range problems {
			out = append(out, h.said(r, l))
		}
	}
	return out, nil
}

// checkRendered: a render's problems, else its files' (confined to the folder, then the harness's smoke without the
// binary's load); nil when they pass. Shared by config check and the admin tree's check.
func (b *Harness) checkRendered(id string, r HarnessRender) []string {
	if len(r.Problems) > 0 {
		return r.Problems
	}
	for _, rel := range sortedKeys(r.Files) {
		if !filepath.IsLocal(rel) {
			return []string{fmt.Sprintf("the harness's render: %q is not a path inside its folder", rel)}
		}
	}
	sm, err := b.harnessSmoke(id, HarnessConfigDir(b.P, id), r.Files, false)
	if err != nil {
		return []string{err.Error()}
	}
	if len(sm.Problems) == 0 {
		return nil
	}
	return sm.Problems
}
