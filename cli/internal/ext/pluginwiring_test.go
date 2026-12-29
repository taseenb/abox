package ext

import (
	"strings"
	"testing"
)

// A plugin's hooks and MCP servers, for a harness running it as commands, are checked with the manifest.
func TestAPluginsWiringIsChecked(t *testing.T) {
	all := func(string) bool { return true }
	wired := func(m map[string]any) {
		p := plugin0(m)
		p["hooks"] = map[string]any{"SessionStart": []any{map[string]any{"run": "dist/start.js", "timeout": 30}},
			"Stop": []any{map[string]any{"run": "dist/stop.js"}}}
		p["mcp_servers"] = map[string]any{"memory": map[string]any{"run": "dist/mcp.js", "env": map[string]any{"MEMORY_HARNESS": "x"}}}
	}
	m := pluginManifest(t, wired)
	if problems := m.Check("ext-oc", all); problems != nil {
		t.Fatalf("a valid wiring: %q", problems)
	}
	if got := m.HarnessPlugins("opencode")[0]; got.Hooks["SessionStart"][0].Timeout != 30 || got.MCPServers["memory"].Env["MEMORY_HARNESS"] != "x" {
		t.Fatalf("parsed: %+v", got)
	}
	for _, c := range []struct {
		name string
		edit func(p map[string]any)
		want string
	}{
		{"an event not a name", func(p map[string]any) { p["hooks"].(map[string]any)["on-stop"] = []any{map[string]any{"run": "a.js"}} }, `harness.opencode.plugins[0].hooks: "on-stop" is not a hook event's name`},
		{"an event without a command", func(p map[string]any) { p["hooks"].(map[string]any)["Stop"] = []any{} }, "harness.opencode.plugins[0].hooks.Stop: no command"},
		{"a script out of the package", func(p map[string]any) {
			p["hooks"].(map[string]any)["Stop"] = []any{map[string]any{"run": "../x.js"}}
		}, `harness.opencode.plugins[0].hooks.Stop[0].run "../x.js" must be a .js or .mjs file`},
		{"a command not a script", func(p map[string]any) {
			p["hooks"].(map[string]any)["Stop"] = []any{map[string]any{"run": "rm -rf ~"}}
		}, `harness.opencode.plugins[0].hooks.Stop[0].run "rm -rf ~" must be`},
		{"a timeout too long", func(p map[string]any) {
			p["hooks"].(map[string]any)["Stop"] = []any{map[string]any{"run": "a.js", "timeout": 601}}
		}, "harness.opencode.plugins[0].hooks.Stop[0].timeout must be 1 to 600 seconds"},
		{"a server not a name", func(p map[string]any) {
			p["mcp_servers"] = map[string]any{"Mem": map[string]any{"run": "a.js"}}
		}, `harness.opencode.plugins[0].mcp_servers: "Mem" is not an MCP server's name`},
		{"a server's script absolute", func(p map[string]any) {
			p["mcp_servers"] = map[string]any{"memory": map[string]any{"run": "/bin/sh.js"}}
		}, `harness.opencode.plugins[0].mcp_servers.memory.run "/bin/sh.js" must be`},
		{"a variable not a name", func(p map[string]any) {
			p["mcp_servers"] = map[string]any{"memory": map[string]any{"run": "a.js", "env": map[string]any{"lower": "x"}}}
		}, `harness.opencode.plugins[0].mcp_servers.memory.env: "lower" is not a variable's name`},
	} {
		m := pluginManifest(t, func(m map[string]any) { wired(m); c.edit(plugin0(m)) })
		if problems := m.Check(m.ID, all); !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Errorf("%s: %q, want %q", c.name, problems, c.want)
		}
	}
}
