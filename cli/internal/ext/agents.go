package ext

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// The agents block's checks, and its MCP servers: a stdio server the extension's tree ships, which each harness's
// render places in its own configuration (as it does for skills), run by the box's Node as the agents. The apply
// places the server's folder in the agents' own ~/.ID/mcp/NAME/ (MCPPlace): the agents cannot read an installed tree.

// AgentsMCP: one MCP server for the agents: the tree's script Run and its environment Env.
type AgentsMCP struct {
	Run string            `json:"run" schema:"required"`
	Env map[string]string `json:"env,omitempty"`
}

// mcpRunPattern: a plain relative path to a .js, .mjs or .ts file.
var mcpRunPattern = regexp.MustCompile(`^[A-Za-z0-9._@+-]+(/[A-Za-z0-9._@+-]+)*\.(m?js|ts)$`)

// MCPDir: the folder of ~/.ID that holds the placed servers.
const MCPDir = "mcp"

// MCPFolder: the folder of extension id's placed servers, ~/.ID/mcp (journaled at install: a removal takes it).
func MCPFolder(id string) string { return Namespace(id) + "/" + MCPDir }

// MCPPlace: server name's folder in extension id's namespace of the agents' home (~/.ID/mcp/NAME).
func MCPPlace(id, name string) string { return MCPFolder(id) + "/" + name }

// AboxMCP: abox's own MCP server's name, which every harness lists: the core's, placed as an extension's server in
// ~/.abox/mcp/abox/ (apply's extmcp.go), so no extension or plugin may name a server so.
const AboxMCP = "abox"

// AboxMCPReserved: the problem of a server named AboxMCP.
const AboxMCPReserved = "The MCP server name abox is reserved for abox."

// SourceDir: the tree's folder placed for the server (Run's), "" when Run sits at the tree's root (the file alone).
func (s AgentsMCP) SourceDir() string {
	if d := path.Dir(s.Run); d != "." {
		return d
	}
	return ""
}

// PlacedRun: the placed script, ~/.ID/mcp/NAME/ and Run's name.
func (s AgentsMCP) PlacedRun(id, name string) string {
	return MCPPlace(id, name) + "/" + path.Base(s.Run)
}

// MCPServerNames: the agents' MCP servers m declares, by name.
func (m *Manifest) MCPServerNames() []string {
	if m == nil || m.Agents == nil {
		return nil
	}
	out := slices.Collect(maps.Keys(m.Agents.MCPServers))
	slices.Sort(out)
	return out
}

func (m *Manifest) checkAgents(p *problems, has Payload) {
	a := m.Agents
	if a == nil {
		return
	}
	for _, dir := range a.Path {
		if err := placed(m.ID, dir, false); err != nil && !m.inNpmPackage(dir) {
			p.add("agents.path: %v", err)
		}
	}
	m.checkAgentsEnv(p, "agents.env", a.Env)
	for _, dir := range a.Dirs {
		if !cleanRelative(dir) {
			p.add("agents.dirs: %q must be a path inside the agents' home", dir)
		} else if agentsOwn("~/" + dir) {
			p.add("agents.dirs: %q is abox's own", "~/"+dir)
		}
	}
	for _, name := range m.MCPServerNames() {
		s, at := a.MCPServers[name], "agents.mcp_servers."+name
		switch {
		case !box.PieceName.MatchString(name):
			p.add("agents.mcp_servers: %q is not an MCP server's name (lowercase letters, digits and dashes, 64 at most)", name)
		case name != m.ID && !strings.HasPrefix(name, m.ID+"-"):
			p.add("agents.mcp_servers: %q is not named after the extension (%s or %s-NAME)", name, m.ID, m.ID)
		}
		switch {
		case !cleanRelative(s.Run) || !mcpRunPattern.MatchString(s.Run):
			p.add("%s.run %q must be a .js, .mjs or .ts file of the extension's folder, a plain relative path", at, s.Run)
		case has != nil:
			m.checkPayload(p, at+".run", s.Run, has)
		}
		m.checkAgentsEnv(p, at+".env", s.Env)
	}
}

// checkAgentsEnv: the agents' variables' rules (agents.env, an MCP server's env): a variable's name, never a reserved
// one, and plain values whose placeholders are {{options.NAME}}, {{agents.home}} and {{agents.uid}} (never a secret).
func (m *Manifest) checkAgentsEnv(p *problems, at string, env map[string]string) {
	for _, name := range sortedKeys(env) {
		switch {
		case !envPattern.MatchString(name):
			p.add("%s: %s is not a variable name (capital letters, digits and _)", at, name)
		case envIsReserved(name):
			p.add("%s: %s is reserved, because it would reach the harness server", at, name)
		}
		if err := checkPlaceholders(env[name], m.Options); err != nil {
			p.add("%s.%s: %v", at, name, err)
		}
	}
}

func init() {
	maps.Copy(schemaRules, map[string]schemaRule{
		"agents.mcp_servers":          {keys: box.PieceName},
		"agents.mcp_servers.NAME.run": {pattern: mcpRunPattern},
		"agents.mcp_servers.NAME.env": {keys: envPattern},
	})
	maps.Copy(schemaText, map[string]string{
		"agents.mcp_servers": "MCP servers (stdio) for the agents, by name: the extension's id or ID-NAME. No two " +
			"extensions or plugins may declare one name. Each harness places them in its own configuration; the box's " +
			"Node runs each as the agents, with what they hold but the model providers' keys (unset). abox copies the " +
			"server's folder into the agents' ~/.ID/mcp/NAME/.",
		"agents.mcp_servers.NAME": "One MCP server.",
		"agents.mcp_servers.NAME.run": "The script, a .js, .mjs or .ts file of the extension's folder (not the " +
			"author's tooling). Its folder is copied with it, so its imports stay inside that folder.",
		"agents.mcp_servers.NAME.env": "Its environment: values by variable name, under agents.env's rules " +
			"({{options.NAME}}, {{agents.home}} and {{agents.uid}}; never a secret).",
	})
}
