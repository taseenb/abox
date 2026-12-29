package engine

import (
	"github.com/taseenb/abox/cli/internal/ext"
)

// mcpFolder journals ~/.ID/mcp, where each harness write places the extension's agents.mcp_servers (apply's
// placeMCPServers), when m declares a server: a removal (and an update that drops the key) removes the folder, which
// the render no longer can once the record is gone. The entry is a plugin's configuration's kind: a path of the agents'
// home, removed with what it holds.
func (e *Extensions) mcpFolder(id string, m *ext.Manifest) error {
	if len(m.MCPServerNames()) == 0 {
		return nil
	}
	return e.assert(id, entry(ext.KindPluginConfig, ext.MCPFolder(id)))
}
