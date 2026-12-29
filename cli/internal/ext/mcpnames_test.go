package ext

import (
	"strings"
	"testing"
)

// mcpExt: extension id with its own MCP servers and, for each harness, one plugin serving the names given.
func mcpExt(id string, own []string, plugins map[string][]string) *Manifest {
	m := &Manifest{ID: id}
	if len(own) > 0 {
		m.Agents = &Agents{MCPServers: map[string]AgentsMCP{}}
		for _, name := range own {
			m.Agents.MCPServers[name] = AgentsMCP{Run: "mcp/server.js"}
		}
	}
	for harness, names := range plugins {
		pl := Plugin{Name: id + "-" + harness, MCPServers: map[string]PluginMCP{}}
		for _, name := range names {
			pl.MCPServers[name] = PluginMCP{Run: "mcp.js"}
		}
		if m.Harness == nil {
			m.Harness = map[string]*HarnessBlock{}
		}
		m.Harness[harness] = &HarnessBlock{Plugins: []Plugin{pl}}
	}
	return m
}

// The MCP servers' names are one name space across the catalog: extension foo's server foo-bar and extension foo-bar's
// own, or a plugin's server and another extension's, are refused where the catalog is checked, each problem naming both
// extensions.
func TestTwoExtensionsMCPServersShareNoName(t *testing.T) {
	for _, c := range []struct {
		name string
		cat  Catalog
		want string
	}{
		{"an id's prefix", Catalog{"foo": mcpExt("foo", []string{"foo-bar"}, nil), "foo-bar": mcpExt("foo-bar", []string{"foo-bar"}, nil)},
			`extension foo-bar: agents.mcp_servers: "foo-bar" is declared by foo too`},
		{"a plugin's server", Catalog{"kb": mcpExt("kb", []string{"kb"}, nil), "zz": mcpExt("zz", nil, map[string][]string{"claude-code": {"kb"}})},
			`extension zz: harness.claude-code.plugins[0].mcp_servers: "kb" is declared by kb too`},
		{"two plugins' servers", Catalog{"aa": mcpExt("aa", nil, map[string][]string{"opencode": {"mem"}}),
			"bb": mcpExt("bb", nil, map[string][]string{"claude-code": {"mem"}})},
			`extension bb: harness.claude-code.plugins[0].mcp_servers: "mem" is declared by aa too`},
	} {
		if got := strings.Join(c.cat.checkDeclared(), "\n"); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q in:\n%s", c.name, c.want, got)
		}
	}
	// one extension's own names are its own: the catalog check passes them (the manifest's check sees its clashes)
	one := mcpExt("foo", []string{"foo"}, map[string][]string{"opencode": {"foo-x"}, "claude-code": {"foo-x"}})
	if got := (Catalog{"foo": one}).checkDeclared(); len(got) != 0 {
		t.Errorf("one extension: %q", got)
	}
}

// Within one extension: a plugin's server may not take an own server's name, nor another plugin's for the same harness;
// plugins for two harnesses may share one, as each harness gets only its own plugins.
func TestOneExtensionsMCPServersShareNoNameInAHarness(t *testing.T) {
	two := func(m *Manifest, harness string, names ...string) *Manifest {
		pl := Plugin{Name: "second", MCPServers: map[string]PluginMCP{}}
		for _, name := range names {
			pl.MCPServers[name] = PluginMCP{Run: "mcp.js"}
		}
		m.Harness[harness].Plugins = append(m.Harness[harness].Plugins, pl)
		return m
	}
	for _, c := range []struct {
		name string
		m    *Manifest
		want string
	}{
		{"an own server's name", mcpExt("foo", []string{"foo"}, map[string][]string{"claude-code": {"foo"}}),
			`harness.claude-code.plugins[0].mcp_servers: "foo" is named in agents.mcp_servers too`},
		{"two plugins for one harness", two(mcpExt("foo", nil, map[string][]string{"claude-code": {"mem"}}), "claude-code", "mem"),
			`harness.claude-code.plugins[1].mcp_servers: "mem" is named in harness.claude-code.plugins[0].mcp_servers too`},
		{"two harnesses", mcpExt("foo", nil, map[string][]string{"claude-code": {"mem"}, "opencode": {"mem"}}), ""},
	} {
		p := problems{}
		c.m.checkMCPNames(&p)
		got := strings.Join(p.list, "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The name abox is abox's own MCP server's, in every harness: no extension's server and no plugin's takes it.
func TestTheMCPServerNameAboxIsReserved(t *testing.T) {
	for _, c := range []struct {
		name string
		m    *Manifest
		want string
	}{
		{"an own server", mcpExt("abox", []string{"abox"}, nil), "agents.mcp_servers.abox: The MCP server name abox is reserved for abox."},
		{"a plugin's server", mcpExt("kb", nil, map[string][]string{"claude-code": {"abox"}}),
			"harness.claude-code.plugins[0].mcp_servers.abox: The MCP server name abox is reserved for abox."},
		{"another name", mcpExt("kb", []string{"kb"}, map[string][]string{"opencode": {"kb-abox"}}), ""},
	} {
		p := problems{prefix: c.m.ID}
		c.m.checkMCPNames(&p)
		got := strings.Join(p.list, "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// the whole check refuses it too
	m := mcpExt("kb", nil, map[string][]string{"claude-code": {"abox"}})
	if got := strings.Join(m.Check("kb", nil), "\n"); !strings.Contains(got, AboxMCPReserved) {
		t.Errorf("the manifest's check: %q", got)
	}
}
