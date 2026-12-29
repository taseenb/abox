package ext

import "regexp"

// A plugin's wiring for a harness that runs it as commands: hook commands and MCP servers, each a package script run
// with the box's Node. The harness's render places them in its own configuration, never a repository's.

// PluginHook: one hook command: the script Run (relative to the plugin's dir) and timeout.
type PluginHook struct {
	Run     string `json:"run" schema:"required"`
	Timeout int    `json:"timeout,omitempty"`
}

// PluginMCP: a stdio MCP server the script Run serves.
type PluginMCP struct {
	Run string            `json:"run" schema:"required"`
	Env map[string]string `json:"env,omitempty"`
}

const PluginHookTimeoutMax = 600

var (
	hookEventPattern = regexp.MustCompile(`^[A-Z][A-Za-z]{1,63}$`)
	mcpNamePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

func (m *Manifest) checkPluginWiring(p *problems, pl HarnessPlugin) {
	for _, ev := range sortedKeys(pl.Hooks) {
		if !hookEventPattern.MatchString(ev) {
			p.add("%s.hooks: %q is not a hook event's name", pl.At, ev)
		}
		if len(pl.Hooks[ev]) == 0 {
			p.add("%s.hooks.%s: no command", pl.At, ev)
		}
		for i, h := range pl.Hooks[ev] {
			at := pl.At + ".hooks." + ev
			if !cleanRelative(h.Run) || !pluginEntryPattern.MatchString(h.Run) {
				p.add("%s[%d].run %q must be a .js or .mjs file of the package, a plain relative path", at, i, h.Run)
			}
			if h.Timeout < 0 || h.Timeout > PluginHookTimeoutMax {
				p.add("%s[%d].timeout must be 1 to %d seconds", at, i, PluginHookTimeoutMax)
			}
		}
	}
	for _, name := range sortedKeys(pl.MCPServers) {
		s := pl.MCPServers[name]
		if !mcpNamePattern.MatchString(name) {
			p.add("%s.mcp_servers: %q is not an MCP server's name (lowercase letters, digits and dashes, 32 at most)", pl.At, name)
		}
		if !cleanRelative(s.Run) || !pluginEntryPattern.MatchString(s.Run) {
			p.add("%s.mcp_servers.%s.run %q must be a .js or .mjs file of the package, a plain relative path", pl.At, name, s.Run)
		}
		for _, k := range sortedKeys(s.Env) {
			if !envPattern.MatchString(k) {
				p.add("%s.mcp_servers.%s.env: %q is not a variable's name", pl.At, name, k)
			}
		}
	}
}

// checkMCPNames: one extension's MCP server names. Its own servers reach every harness and a plugin's reach its
// harness, whose render keeps one server of a name: no server takes abox's own (AboxMCP), no plugin's server takes an
// own server's name, and no two plugins for one harness share one (plugins for two harnesses may, as no harness gets
// both).
func (m *Manifest) checkMCPNames(p *problems) {
	own := map[string]bool{}
	for _, name := range m.MCPServerNames() {
		if own[name] = true; name == AboxMCP {
			p.add("agents.mcp_servers.%s: %s", name, AboxMCPReserved)
		}
	}
	given := map[string]string{}
	for _, pl := range m.AllPlugins() {
		for _, name := range sortedKeys(pl.MCPServers) {
			switch other, ok := given[pl.Harness+"/"+name]; {
			case name == AboxMCP:
				p.add("%s.mcp_servers.%s: %s", pl.At, name, AboxMCPReserved)
			case own[name]:
				p.add("%s.mcp_servers: %q is named in agents.mcp_servers too", pl.At, name)
			case ok:
				p.add("%s.mcp_servers: %q is named in %s.mcp_servers too", pl.At, name, other)
			default:
				given[pl.Harness+"/"+name] = pl.At
			}
		}
	}
}
