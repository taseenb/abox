package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"
)

// mcpRelease puts ext-mcp VERSION in w's catalog, with an agents' MCP server when server is set.
func mcpRelease(w *extWorld, version string, server bool) {
	w.t.Helper()
	agents := ""
	if server {
		agents = `, "agents": {"mcp_servers": {"ext-mcp": {"run": "mcp/server.js"}}}`
	}
	manifest := fmt.Sprintf(`{"id": "ext-mcp", "version": %q, "name": "MCP test", "description": "An MCP server.", "icon": "icon.png"%s}`, version, agents)
	dir := filepath.Join(w.catalog, "ext-mcp")
	if err := os.MkdirAll(filepath.Join(dir, "mcp"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ext.ManifestFile), []byte(manifest), 0o644); err != nil {
		w.t.Fatal(err)
	}
	writeIcon(w.t, dir)
	if err := os.WriteFile(filepath.Join(dir, "mcp", "server.js"), []byte("console.log(1)\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	if err := w.e.Load(); err != nil {
		w.t.Fatalf("%v\n%s", err, w.text())
	}
}

// placeMCP stands for the harness write, which copies the server into the agents' ~/.ext-mcp/mcp/ext-mcp/.
func placeMCP(w *extWorld) string {
	w.t.Helper()
	folder := filepath.Join(w.home, ".ext-mcp", "mcp")
	if err := os.MkdirAll(filepath.Join(folder, "ext-mcp"), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "ext-mcp", "server.js"), []byte("console.log(1)\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return folder
}

// The folder the harness write places the servers in is the extension's: its removal takes it, once the render no
// longer knows the id.
func TestARemovalDeletesThePlacedMCPServers(t *testing.T) {
	w := newExtWorld(t)
	mcpRelease(w, "1.0.0", true)
	w.mustApply(w.desired(`{"extensions": {"ext-mcp": {}}}`))
	if _, ok := w.state()["ext-mcp"].Journal.Get(ext.KindPluginConfig, "~/.ext-mcp/mcp"); !ok {
		t.Fatalf("the journal has no entry for ~/.ext-mcp/mcp: %+v", w.state()["ext-mcp"].Journal)
	}
	folder := placeMCP(w)
	w.mustApply(w.desired(`{"extensions": {}}`))
	if _, err := os.Lstat(folder); err == nil {
		t.Errorf("%s stayed after the removal", folder)
	}
}

func TestAnUpdateWithoutTheMCPServersDeletesTheirFolder(t *testing.T) {
	w := newExtWorld(t)
	mcpRelease(w, "1.0.0", true)
	w.mustApply(w.desired(`{"extensions": {"ext-mcp": {}}}`))
	folder := placeMCP(w)
	mcpRelease(w, "1.1.0", true)
	w.mustApply(w.desired(`{"extensions": {"ext-mcp": {}}}`))
	if _, err := os.Lstat(filepath.Join(folder, "ext-mcp", "server.js")); err != nil {
		t.Fatalf("an update that keeps the server removed its folder: %v", err)
	}
	mcpRelease(w, "1.2.0", false)
	w.mustApply(w.desired(`{"extensions": {"ext-mcp": {}}}`))
	if _, err := os.Lstat(folder); err == nil {
		t.Errorf("%s stayed after an update without the key", folder)
	}
	if _, ok := w.state()["ext-mcp"].Journal.Get(ext.KindPluginConfig, "~/.ext-mcp/mcp"); ok {
		t.Error("the journal kept the folder's entry")
	}
}
