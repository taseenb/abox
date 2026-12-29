package ext

import (
	"slices"
	"strings"
	"testing"
)

func mcpManifest(t *testing.T, servers map[string]any) *Manifest {
	t.Helper()
	return pluginManifest(t, func(m map[string]any) {
		delete(m, "harness")
		m["agents"] = map[string]any{"mcp_servers": servers}
	})
}

// agents.mcp_servers.NAME {run, env}: the name is the id or ID-NAME, run a .js, .mjs or .ts file the tree ships (not
// the author's tooling), env under agents.env's rules; each refusal names the key and the rule.
func TestTheAgentsMCPServersAreChecked(t *testing.T) {
	tree := map[string]bool{"mcp/server.ts": true, "server.mjs": true, "test/fake.js": true}
	has := func(rel string) bool { return tree[rel] && !AuthorTooling(rel) } // as a tree reads: the tooling never ships
	good := mcpManifest(t, map[string]any{
		"ext-oc":     map[string]any{"run": "mcp/server.ts", "env": map[string]any{"PORT": "{{options.port}}", "HOME_DIR": "{{agents.home}}"}},
		"ext-oc-two": map[string]any{"run": "server.mjs"}})
	if problems := good.Check("ext-oc", has); problems != nil {
		t.Fatalf("a good declaration: %q", problems)
	}
	if got := good.MCPServerNames(); !slices.Equal(got, []string{"ext-oc", "ext-oc-two"}) {
		t.Errorf("names %q", got)
	}
	s := good.Agents.MCPServers["ext-oc"]
	if s.SourceDir() != "mcp" || s.PlacedRun("ext-oc", "ext-oc") != "~/.ext-oc/mcp/ext-oc/server.ts" ||
		good.Agents.MCPServers["ext-oc-two"].SourceDir() != "" {
		t.Errorf("the placement: %q %q", s.SourceDir(), s.PlacedRun("ext-oc", "ext-oc"))
	}
	for _, c := range []struct {
		name   string
		server map[string]any
		want   string
	}{
		{"a name not the id's", map[string]any{"memory": map[string]any{"run": "server.mjs"}},
			`agents.mcp_servers: "memory" is not named after the extension (ext-oc or ext-oc-NAME)`},
		{"a name not a name", map[string]any{"Ext-oc": map[string]any{"run": "server.mjs"}},
			`agents.mcp_servers: "Ext-oc" is not an MCP server's name`},
		{"an absolute run", map[string]any{"ext-oc": map[string]any{"run": "/usr/bin/x.js"}},
			`agents.mcp_servers.ext-oc.run "/usr/bin/x.js" must be a .js, .mjs or .ts file of the extension's folder`},
		{"a run out of the tree", map[string]any{"ext-oc": map[string]any{"run": "../x.js"}},
			`agents.mcp_servers.ext-oc.run "../x.js" must be`},
		{"a run not a script", map[string]any{"ext-oc": map[string]any{"run": "mcp/server.py"}},
			`agents.mcp_servers.ext-oc.run "mcp/server.py" must be`},
		{"a run of the author's tooling", map[string]any{"ext-oc": map[string]any{"run": "test/fake.js"}},
			`agents.mcp_servers.ext-oc.run: test/fake.js is the author's tooling`},
		{"a run missing", map[string]any{"ext-oc": map[string]any{"run": "mcp/gone.js"}},
			`agents.mcp_servers.ext-oc.run: mcp/gone.js is missing`},
		{"a bad env name", map[string]any{"ext-oc": map[string]any{"run": "server.mjs", "env": map[string]any{"bad-name": "x"}}},
			`agents.mcp_servers.ext-oc.env: bad-name is not a variable name`},
		{"a secret in env", map[string]any{"ext-oc": map[string]any{"run": "server.mjs", "env": map[string]any{"TOKEN": "{{credentials.ext_oc_key}}"}}},
			`agents.mcp_servers.ext-oc.env.TOKEN: {{credentials.ext_oc_key}} is not a known placeholder`},
		{"an option it lacks", map[string]any{"ext-oc": map[string]any{"run": "server.mjs", "env": map[string]any{"X": "{{options.nope}}"}}},
			`agents.mcp_servers.ext-oc.env.X: {{options.nope}} names no option`},
	} {
		problems := mcpManifest(t, c.server).Check("ext-oc", has)
		if !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Errorf("%s: %q, want %q", c.name, problems, c.want)
		}
	}
}

// The consent names each MCP server, its script and what it runs as: RiskElevated.
func TestAnAgentsMCPServerIsElevated(t *testing.T) {
	m := mcpManifest(t, map[string]any{"ext-oc": map[string]any{"run": "mcp/server.ts"}})
	r := m.Risk(nil)
	want := RiskReason{RiskElevated, "an MCP server ext-oc for the agents (mcp/server.ts): code the agents' harness runs, as the agents, with what they hold but the model providers' keys"}
	if r.Level != RiskElevated || !slices.Contains(r.Reasons, want) {
		t.Errorf("risk %+v", r)
	}
}
