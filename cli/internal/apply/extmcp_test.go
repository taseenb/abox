package apply

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const mcpManifestJSON = `{"id": "ext-mcp", "version": "1.0.0", "name": "MCP", "description": "An MCP server for the agents.", "icon": "icon.png",
  "options": {"port": {"type": "number", "format": "port", "default": 18123, "description": "A port."}},
  "agents": {"mcp_servers": {"ext-mcp": {"run": "mcp/server.mjs", "env": {"PORT": "{{options.port}}"}},
    "ext-mcp-solo": {"run": "solo.js"}}}}`

// writeAboxMCP writes abox's own MCP server's folder in the release tree src (runner/src/mcp/: its script and its kit).
func writeAboxMCP(t *testing.T, src string) {
	t.Helper()
	for rel, text := range map[string]string{"abox-mcp.ts": "import './contracts/handoff.ts'\n", "contracts/handoff.ts": "export {}\n"} {
		path := filepath.Join(src, "runner", "src", "mcp", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeMCPExt writes the ext-mcp extension in the release tree: a server's folder (its script and what it imports) and a
// script at the tree's root.
func writeMCPExt(w *pluginWorld) string {
	dir := filepath.Join(w.b.Src, "extensions", "ext-mcp")
	w.write(filepath.Join(dir, ext.ManifestFile), mcpManifestJSON, 0o644)
	w.write(filepath.Join(dir, "icon.png"), string(ext.PlaceholderIcon()), 0o644)
	w.write(filepath.Join(dir, "mcp", "server.mjs"), "import './lib.mjs'\n", 0o644)
	w.write(filepath.Join(dir, "mcp", "lib.mjs"), "export {}\n", 0o644)
	w.write(filepath.Join(dir, "solo.js"), "// solo\n", 0o644)
	return dir
}

// the render request carries each configured extension's agents.mcp_servers by name: the box's Node,
// the script placed in the agents' ~/.ID/mcp/NAME/, its environment filled; none for an extension the box does not ask for.
// abox's own server is in every request: ~/.abox/mcp/abox/abox-mcp.ts, no environment.
func TestTheRenderRequestCarriesTheAgentsMCPServers(t *testing.T) {
	w := newPluginWorld(t)
	seen := w.renderRequests()
	writeMCPExt(w)
	req := w.lastRender(seen, `{"schema_version": 4, "extensions": {"opencode": {}, "ext-mcp": {"port": 18200}}}`)
	node := ext.NodeBin(w.b.P.Tree)
	own := harnessMCPServer{Ext: "abox", Name: "abox", Command: []string{node, w.home + "/.abox/mcp/abox/abox-mcp.ts"}, Env: map[string]string{}}
	want := []harnessMCPServer{own,
		{Ext: "ext-mcp", Name: "ext-mcp", Command: []string{node, w.home + "/.ext-mcp/mcp/ext-mcp/server.mjs"}, Env: map[string]string{"PORT": "18200"}},
		{Ext: "ext-mcp", Name: "ext-mcp-solo", Command: []string{node, w.home + "/.ext-mcp/mcp/ext-mcp-solo/solo.js"}, Env: map[string]string{}},
	}
	if !reflect.DeepEqual(req.MCPServers, want) {
		t.Errorf("the servers %+v\nwant %+v", req.MCPServers, want)
	}
	if req := w.lastRender(seen, `{"schema_version": 4, "extensions": {"opencode": {}}}`); !reflect.DeepEqual(req.MCPServers, []harnessMCPServer{own}) {
		t.Errorf("the servers of an extension the box does not ask for: %+v", req.MCPServers)
	}
}

// The write places each server's folder in ~/.ID/mcp/NAME/ (the agents' 0700), afresh; a folder there no server names
// is removed at the next render, a recorded extension's too once it declares none; a link on the way is refused.
func TestTheAgentsMCPServersArePlacedInTheirNamespace(t *testing.T) {
	w := newPluginWorld(t)
	src := writeMCPExt(w)
	cat, _ := Catalog(w.b.S.FS, w.b.Src, w.b.P)
	_, places, err := w.b.mcpServers(cat, ext.Desired{"ext-mcp": {"port": 18123}}, nil)
	if err != nil || len(places) != 3 || places[0].Name != "abox" {
		t.Fatalf("places %+v: %v", places, err)
	}
	withoutExtMCP := []mcpPlacement{places[0], places[2]}
	ns := filepath.Join(w.home, ".ext-mcp")
	w.write(filepath.Join(ns, "mcp", "ext-mcp", "stale.js"), "old\n", 0o644)
	w.write(filepath.Join(ns, "mcp", "gone", "x.js"), "old\n", 0o644)
	if _, err := w.b.placeMCPServers(places); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"mcp/ext-mcp/server.mjs": "import './lib.mjs'\n", "mcp/ext-mcp/lib.mjs": "export {}\n",
		"mcp/ext-mcp-solo/solo.js": "// solo\n"} {
		if got := w.read(filepath.Join(ns, file)); got != want {
			t.Errorf("%s: %q, want %q", file, got, want)
		}
	}
	// abox's own server: the tree's runner/src/mcp/ whole, in ~/.abox/mcp/abox/ (the agents' 0700)
	for file, want := range map[string]string{"abox-mcp.ts": "import './contracts/handoff.ts'\n", "contracts/handoff.ts": "export {}\n"} {
		if got := w.read(filepath.Join(w.home, ".abox", "mcp", "abox", file)); got != want {
			t.Errorf("~/.abox/mcp/abox/%s: %q, want %q", file, got, want)
		}
	}
	for _, dir := range []string{".abox", ".abox/mcp", ".abox/mcp/abox"} {
		if info, err := os.Stat(filepath.Join(w.home, dir)); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("~/%s: %v %v, want the agents' 0700", dir, info.Mode(), err)
		}
	}
	for _, gone := range []string{"mcp/ext-mcp/stale.js", "mcp/gone"} {
		if _, err := os.Lstat(filepath.Join(ns, gone)); !os.IsNotExist(err) {
			t.Errorf("%s is left: %v", gone, err)
		}
	}
	for _, dir := range []string{"", "mcp", "mcp/ext-mcp", "mcp/ext-mcp-solo"} {
		if info, err := os.Stat(filepath.Join(ns, dir)); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("~/.ext-mcp/%s: %v %v, want the agents' 0700", dir, info.Mode(), err)
		}
	}
	// the next render without one server drops its folder
	if _, err := w.b.placeMCPServers(withoutExtMCP); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(ns, "mcp", "ext-mcp")); !os.IsNotExist(err) {
		t.Errorf("a server that no extension declares is left: %v", err)
	}
	// a recorded extension that declares none now: its folders go
	w.write(w.b.P.Instance, strings.ReplaceAll(pluginRecord, "ext-oc", "ext-mcp"), 0o644)
	if _, err := w.b.placeMCPServers(nil); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Join(ns, "mcp")); err != nil || len(entries) != 0 {
		t.Errorf("a recorded extension's servers are left: %v %v", entries, err)
	}
	// a link in the source is refused, and one on the way in the home
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "mcp", "evil.mjs")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.placeMCPServers(places); err == nil || !strings.Contains(err.Error(), "could not place the MCP server ext-mcp") {
		t.Errorf("a link in the server's folder: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(ns, "mcp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(ns, "mcp")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.placeMCPServers(withoutExtMCP); err == nil {
		t.Error("a link on the way into ~/.ext-mcp/mcp is followed")
	}
	// abox's own server that cannot be placed fails the apply, not an extension
	if err := os.RemoveAll(filepath.Join(w.b.Src, "runner", "src", "mcp")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(w.home, ".abox", "mcp", "abox")); err != nil {
		t.Fatal(err)
	}
	var failed *ExtensionsFailed
	if _, err := w.b.placeMCPServers(places[:1]); err == nil || errors.As(err, &failed) || !strings.HasPrefix(err.Error(), "abox's MCP server: ") {
		t.Errorf("abox's own server not placed: %v", err)
	}
}

// The harness's write places the servers: ConvergeHarnessFiles leaves the folder in the agents' home.
func TestTheHarnessWritePlacesTheAgentsMCPServers(t *testing.T) {
	w := newPluginWorld(t)
	w.renderRequests()
	writeMCPExt(w)
	w.write(w.b.P.ConfigDeployed, `{"schema_version": 4, "extensions": {"opencode": {}, "ext-mcp": {}}}`+"\n", 0o644)
	if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	if got := w.read(filepath.Join(w.home, ".ext-mcp", "mcp", "ext-mcp-solo", "solo.js")); got != "// solo\n" {
		t.Errorf("the placed script: %q", got)
	}
}

// a placed folder that holds its source's files is kept as it is; a changed one is swapped in
// whole (nothing staged is left) and named changed, so the harness that holds the old code can be restarted.
func TestAChangedMCPServerIsSwappedInAndNamed(t *testing.T) {
	w := newPluginWorld(t)
	src := writeMCPExt(w)
	cat, _ := Catalog(w.b.S.FS, w.b.Src, w.b.P)
	_, places, err := w.b.mcpServers(cat, ext.Desired{"ext-mcp": {"port": 18123}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := w.b.placeMCPServers(places); err != nil || len(changed) != 0 {
		t.Fatalf("the first placement: changed %+v, %v", changed, err)
	}
	ns := filepath.Join(w.home, ".ext-mcp", "mcp")
	before, _ := os.Lstat(filepath.Join(ns, "ext-mcp"))
	if changed, err := w.b.placeMCPServers(places); err != nil || len(changed) != 0 {
		t.Errorf("an unchanged tree: changed %+v, %v", changed, err)
	}
	if after, err := os.Lstat(filepath.Join(ns, "ext-mcp")); err != nil || !os.SameFile(before, after) {
		t.Errorf("an unchanged server's folder is written again: %v", err)
	}
	w.write(filepath.Join(src, "mcp", "lib.mjs"), "export const v = 2\n", 0o644)
	changed, err := w.b.placeMCPServers(places)
	if err != nil || len(changed) != 1 || changed[0].Name != "ext-mcp" {
		t.Fatalf("a changed file: changed %+v, %v", changed, err)
	}
	if got := w.read(filepath.Join(ns, "ext-mcp", "lib.mjs")); got != "export const v = 2\n" {
		t.Errorf("the swapped file: %q", got)
	}
	// a file that the source lacks is a change too
	w.write(filepath.Join(ns, "ext-mcp-solo", "extra.js"), "x\n", 0o644)
	if changed, err := w.b.placeMCPServers(places); err != nil || len(changed) != 1 || changed[0].Name != "ext-mcp-solo" {
		t.Errorf("an extra file: changed %+v, %v", changed, err)
	}
	// a file the place lacks (one the source gained) is a change too: every file of the source is counted
	w.write(filepath.Join(src, "mcp", "new.mjs"), "export const n = 1\n", 0o644)
	if changed, err := w.b.placeMCPServers(places); err != nil || len(changed) != 1 || changed[0].Name != "ext-mcp" {
		t.Errorf("a file the place lacks: changed %+v, %v", changed, err)
	}
	if got := w.read(filepath.Join(ns, "ext-mcp", "new.mjs")); got != "export const n = 1\n" {
		t.Errorf("the source's new file: %q", got)
	}
	entries, _ := os.ReadDir(ns)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("%s is left in ~/.ext-mcp/mcp", e.Name())
		}
	}
}

// A changed server owes the harness a restart only when a file the render names as read at start lists it.
func TestAChangedMCPServerOwesTheRestartOfAHarnessThatHoldsIt(t *testing.T) {
	p := mcpPlacement{Ext: "ext-mcp", Name: "ext-mcp", Dest: "/home/agents/.ext-mcp/mcp/ext-mcp"}
	files := map[string]string{"opencode.jsonc": `{"command": ["node", "/home/agents/.ext-mcp/mcp/ext-mcp/server.mjs"]}`}
	for _, c := range []struct {
		name    string
		r       HarnessRender
		changed []mcpPlacement
		want    bool
	}{
		{"listed in a restart input", HarnessRender{Files: files, Restart: []string{"opencode.jsonc"}}, []mcpPlacement{p}, true},
		{"unchanged", HarnessRender{Files: files, Restart: []string{"opencode.jsonc"}}, nil, false},
		{"no restart input named", HarnessRender{Files: files}, []mcpPlacement{p}, false},
		{"listed in a file read per session", HarnessRender{Files: files, Restart: []string{"commands"}}, []mcpPlacement{p}, false},
	} {
		if got := mcpHeldAtStart(c.r, c.changed); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Through the harness's write: a changed server listed in a restart input sets ServerOwed; an unchanged one does not.
func TestTheHarnessWriteOwesARestartForAChangedMCPServer(t *testing.T) {
	w := newPluginWorld(t)
	dest := w.home + "/.ext-mcp/mcp/ext-mcp/server.mjs"
	files := map[string]string{"opencode.jsonc": `{"mcp": "` + dest + `"}` + "\n"}
	answer, _ := json.Marshal(map[string]any{"result": map[string]any{"files": files, "home": map[string]string{},
		"problems": []string{}, "notes": []string{}, "restart": []string{"opencode.jsonc"}}})
	w.run.OnCmd(func(c sys.Cmd) bool { return len(c.Args) > 2 && c.Args[1] == "export" && c.Args[2] == "render" }).
		Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: answer} })
	w.renderRequests()
	src := writeMCPExt(w)
	w.write(w.b.P.ConfigDeployed, `{"schema_version": 4, "extensions": {"opencode": {}, "ext-mcp": {}}}`+"\n", 0o644)
	for i, edit := range []string{"", "", "export const v = 2\n"} {
		if edit != "" {
			w.write(filepath.Join(src, "mcp", "lib.mjs"), edit, 0o644)
		}
		w.b.ServerOwed = false
		if err := w.b.ConvergeHarnessFiles(w.b.P.ConfigDeployed); err != nil {
			t.Fatalf("write %d: %v %s", i, err, w.err.String())
		}
		if want := edit != ""; w.b.ServerOwed != want {
			t.Errorf("write %d: ServerOwed %v, want %v", i, w.b.ServerOwed, want)
		}
	}
}

// The request lists the servers by (name, extension) whatever the desired map's order, and the
// placements follow them; the catalog refuses a shared name, so the second key is only the render's defence.
func TestTheMCPServersAreInOneOrder(t *testing.T) {
	w := newPluginWorld(t)
	server := func(id string, names ...string) *ext.Manifest {
		m := &ext.Manifest{ID: id, Dir: filepath.Join(w.b.Src, "extensions", id), Agents: &ext.Agents{MCPServers: map[string]ext.AgentsMCP{}}}
		for _, n := range names {
			m.Agents.MCPServers[n] = ext.AgentsMCP{Run: n + ".js"}
		}
		return m
	}
	cat := ext.Catalog{"foo": server("foo", "foo-bar", "foo-z"), "foo-bar": server("foo-bar", "foo-bar"), "ab": server("ab", "ab")}
	desired := ext.Desired{"foo": {}, "foo-bar": {}, "ab": {}}
	want := []string{"ab ab", "abox abox", "foo-bar foo", "foo-bar foo-bar", "foo-z foo"}
	for range 20 {
		servers, places, err := w.b.mcpServers(cat, desired, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got, placed []string
		for i, s := range servers {
			got = append(got, s.Name+" "+s.Ext)
			placed = append(placed, places[i].Name+" "+places[i].Ext)
		}
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(placed, want) {
			t.Fatalf("servers %v, places %v, want %v", got, placed, want)
		}
	}
}

// An MCP server starts with the harness's environment, which holds the provider keys: its command is env with each
// key unset; with no key sealed it is the command itself.
func TestAnMCPServerStartsWithoutTheProviderKeys(t *testing.T) {
	w := newPluginWorld(t)
	seen := w.renderRequests()
	writeMCPExt(w)
	w.write(filepath.Join(w.b.P.Credstore, "abox-provider-deepseek.cred"), "sealed", 0o600)
	req := w.lastRender(seen, `{"schema_version": 4, "providers": {"deepseek": {"env": ["DEEPSEEK_API_KEY"]}}, `+
		`"extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}, "ext-mcp": {"port": 18200}}}`)
	node := ext.NodeBin(w.b.P.Tree)
	want := []string{"/usr/bin/env", "-u", "DEEPSEEK_API_KEY", node, w.home + "/.ext-mcp/mcp/ext-mcp/server.mjs"}
	if len(req.MCPServers) != 3 || !reflect.DeepEqual(req.MCPServers[1].Command, want) {
		t.Errorf("the server's command %+v\nwant %q", req.MCPServers, want)
	}
	// abox's own server too
	if want := []string{"/usr/bin/env", "-u", "DEEPSEEK_API_KEY", node, w.home + "/.abox/mcp/abox/abox-mcp.ts"}; len(req.MCPServers) == 0 ||
		!reflect.DeepEqual(req.MCPServers[0].Command, want) {
		t.Errorf("abox's server's command %+v\nwant %q", req.MCPServers, want)
	}
	if got := mcpCommand(nil, []string{"node", "s.mjs"}); !reflect.DeepEqual(got, []string{"node", "s.mjs"}) {
		t.Errorf("with no key: %q", got)
	}
}

// A link at an extension's ~/.ID fails only that extension: the other's server is placed, and the error is an
// *ExtensionsFailed naming it, which the config apply carries to its end.
func TestAnMCPPlacementFailsOnlyItsExtension(t *testing.T) {
	w := newPluginWorld(t)
	writeMCPExt(w)
	other := filepath.Join(w.b.Src, "extensions", "ext-two")
	w.write(filepath.Join(other, "two.mjs"), "// two\n", 0o644)
	ns := filepath.Join(w.home, ".ext-mcp")
	if err := os.Symlink(t.TempDir(), ns); err != nil {
		t.Fatal(err)
	}
	places := []mcpPlacement{
		{Ext: "ext-mcp", Name: "ext-mcp-solo", Src: filepath.Join(w.b.Src, "extensions", "ext-mcp", "solo.js"), File: "solo.js",
			Dest: filepath.Join(ns, "mcp", "ext-mcp-solo")},
		{Ext: "ext-two", Name: "ext-two", Src: filepath.Join(other, "two.mjs"), File: "two.mjs",
			Dest: filepath.Join(w.home, ".ext-two", "mcp", "ext-two")},
	}
	_, err := w.b.placeMCPServers(places)
	var failed *ExtensionsFailed
	if !errors.As(err, &failed) || !reflect.DeepEqual(failed.IDs(), []string{"ext-mcp"}) {
		t.Fatalf("the failure %v, want ext-mcp's alone", err)
	}
	if got := w.read(filepath.Join(w.home, ".ext-two", "mcp", "ext-two", "two.mjs")); got != "// two\n" {
		t.Errorf("the other extension's server: %q", got)
	}
	if !strings.Contains(err.Error(), "extension ext-mcp: its MCP server ext-mcp-solo:") {
		t.Errorf("the words: %v", err)
	}
	if got := joinFailed(failed, &ExtensionsFailed{Failures: []ExtensionFailure{{"ext-mcp", err}, {"ext-x", err}}}); !reflect.DeepEqual(got.IDs(), []string{"ext-mcp", "ext-x"}) {
		t.Errorf("joined %q", got.IDs())
	}
	if joinFailed(nil, nil) != nil {
		t.Error("joined nothing")
	}
}
