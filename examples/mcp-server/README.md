# mcp-server

An MCP server for the agents, declared once and placed by each harness: `agents.mcp_servers` in `extension.json`
names the script and its environment. The extension names no harness: Claude Code's and OpenCode's renders each put
the server in their own configuration, as they do for skills.

- `extension.json`: the option `greeting`, and the server `mcp-server` (`run: mcp/server.ts`, with `GREETING` from
  the option). A server's name is the extension's id or `ID-NAME`. No two extensions or plugins may declare one name.
  `"abox": ">=0.44.0"`: the abox versions it works with. An older abox refuses the extension and names both versions.
- `mcp/server.ts`: the server, in plain Node with no dependency: JSON-RPC 2.0 over stdin and stdout, one message a
  line. It answers `initialize`, `ping`, `tools/list` and `tools/call`, and has one tool, `greet`. abox copies its
  folder (`mcp/`) into the agents' `~/.mcp-server/mcp/mcp-server/`, and the box's Node runs it as the agents.
- `test/server.test.ts`: starts the server and speaks the protocol. It never ships.

The consent shows the server as an elevated line. The agents' harness runs this code as the agents, with what they hold.
abox removes the model providers' keys from the server's environment. This guards against a mistake, not against hostile
code: the server can still read the harness's own process, which holds the keys.

```sh
abox ext validate --show examples/mcp-server
node --test examples/mcp-server/test/server.test.ts
abox ext dev examples/mcp-server
```
