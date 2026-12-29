// The extensions' MCP servers (agents.mcp_servers): each one OpenCode's local server in opencode.jsonc's
// mcp.servers (the shape layer A's checked mcp takes, layera.ts), run by the box's Node from the agents' own
// ~/.ID/mcp/NAME/, where the apply places it. Layer A's mcp is merged by server name: abox's, then the admin's; a name
// both give keeps the admin's entry, with a problem. The person's session gets none of them: like the skills and the
// plugins, they run from the agents' home. Every agents' document bounds MCP (mcp.timeout): a server's start, its
// tool list and one call; layer A's own mcp.timeout replaces it, and the run's activity still counts a call up to the bound.
import { CALL_BOUND_MS } from "../contracts/agent-harness@1/activity.ts";
import { field, isObj, Num, type Obj, type Value } from "./json.ts";

/** OpenCode's bounds on MCP (ms): a server's start and its tool list as Claude Code's, one call agent-harness@1's bound. */
export const MCP_TIMEOUT: Readonly<Record<"startup" | "catalog" | "execution", number>> = {
  startup: 60_000,
  catalog: 60_000,
  execution: CALL_BOUND_MS,
};

/** The agents' mcp: the extensions' servers (none: no key) and the bounds. */
export function agentsMCP(servers: Obj): Obj {
  const mcp: Obj = new Map();
  if (servers.size > 0) mcp.set("servers", servers);
  mcp.set("timeout", new Map<string, Value>(Object.entries(MCP_TIMEOUT).map(([k, ms]) => [k, new Num(String(ms))])));
  return mcp;
}

// McpServerRequest: one of the request's mcp_servers: command is the box's Node and the placed script.
export interface McpServerRequest {
  ext: string;
  name: string;
  command: string[];
  env?: Record<string, string> | null;
}

const byName = (a: McpServerRequest, b: McpServerRequest) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// extServers: the request's servers as OpenCode's mcp.servers, by name, and each name's extension; a name another
// extension gave first is a problem.
export function extServers(list: McpServerRequest[], problems: string[]): { servers: Obj; owners: Map<string, string> } {
  const servers: Obj = new Map();
  const owners = new Map<string, string>();
  for (const s of [...list].sort(byName)) {
    if (owners.has(s.name)) {
      problems.push(`the MCP server ${s.name} of extension ${s.ext} is extension ${owners.get(s.name)}'s too`);
      continue;
    }
    const server: Obj = new Map<string, Value>([["type", "local"], ["command", [...s.command]]]);
    const env = Object.entries(s.env ?? {});
    if (env.length > 0) server.set("environment", new Map<string, Value>(env));
    servers.set(s.name, server);
    owners.set(s.name, s.ext);
  }
  return { servers, owners };
}

// mergeMCP: layer A's mcp over abox's (mine: {servers?, timeout}): its keys over abox's (its timeout replaces abox's), its
// servers after abox's by name, the admin's entry kept where both name one, with a problem that refuses the write and that
// names the admin tree's file by its root (root/opencode.jsonc), as layer A's checks do, so the admin files' check finds
// it. Without abox's servers, layer A's servers as written.
export function mergeMCP(mine: Value | undefined, theirs: Value, owners: Map<string, string>, problems: string[], root: string): Value {
  if (!isObj(theirs)) return theirs;
  const out: Obj = new Map(theirs);
  if (isObj(mine)) for (const [k, v] of mine) if (!out.has(k)) out.set(k, v);
  const servers = field(mine, "servers");
  if (!isObj(servers)) return out;
  const merged: Obj = new Map(servers);
  const own = theirs.get("servers");
  if (isObj(own)) {
    for (const [name, srv] of own) {
      if (merged.has(name)) {
        problems.push(`${root}/opencode.jsonc: the MCP server ${name} is both yours and extension ${owners.get(name)}'s, so ` +
          "the harness's configuration is not written until one is renamed. Rename yours, then run sudo abox config sync");
      }
      merged.set(name, srv);
    }
  }
  out.set("servers", merged);
  return out;
}

// withoutExtServers: the agents' document for the person's session: its mcp layer A's as written, none without one.
export function withoutExtServers(doc: Obj, layer: Value | undefined): Obj {
  if (!doc.has("mcp")) return doc;
  const out: Obj = new Map(doc);
  const theirs = field(layer, "mcp");
  if (theirs === undefined) out.delete("mcp");
  else out.set("mcp", theirs);
  return out;
}
