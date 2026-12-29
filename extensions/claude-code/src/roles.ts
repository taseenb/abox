// The core's roles as Claude Code takes them: a session's role is its system prompt (Claude Code's preset with the
// role's prompt and AGENTS.md appended); the lead gets builder and reviewer as subagents; the explorer
// answers a question with no subagent and no editing, web or abox tool. A role's `tools`: `write`
// every tool, `read` all but the editing tools (the shell stays: the lead and the reviewer run the setup and test
// commands), `none` no tool at all (triage).
import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { AgentDefinition } from "./sdk.ts";

/** The contract's roles (agent-harness@1's one list). */
export { ROLES } from "../contracts/agent-harness@1/types.ts";

/** The tools a read role never gets. */
export const WRITE_TOOLS = ["Edit", "Write", "NotebookEdit"];

/** abox's handoff (its MCP server `abox`): the lead's alone; no subagent gets it. */
export const HANDOFF_TOOL = "mcp__abox__handoff";
/** abox's questions to the people (the same server): the lead's alone too. */
export const ASK_PEOPLE_TOOL = "mcp__abox__ask_people";
/**
 * The explorer's denied tools: it answers a question and changes nothing, so no editing tool, no
 * subagent, no web and neither abox tool; it keeps the shell and the reads. It gets no MCP server at all (no Memory
 * retain, no network tool), as triage (`sessionSetup`'s `mcp`).
 */
export const EXPLORER_DENIED = [...WRITE_TOOLS, "Task", "Agent", "WebFetch", "WebSearch", HANDOFF_TOOL, ASK_PEOPLE_TOOL];

type RoleTools = "read" | "write" | "none";

interface Role {
  description: string;
  tools: RoleTools;
  prompt: string;
}

export function parseRole(file: string): Role {
  if (!file.startsWith("---\n")) throw new Error("a role starts with front matter (---)");
  const end = file.indexOf("\n---\n", 3);
  if (end < 0) throw new Error("a role's front matter has no end (---)");
  const front = file.slice(4, end).split("\n");
  const value = (key: string) => front.find((l) => l.startsWith(`${key}: `))?.slice(key.length + 2).trim();
  const description = value("description");
  const tools = value("tools");
  if (!description) throw new Error("the role has no description");
  if (tools !== "read" && tools !== "write" && tools !== "none") throw new Error("the role's tools must be read, write or none");
  return { description, tools, prompt: file.slice(end + 5) };
}

/** The roles of the tree (ABOX_TREE: /opt/abox), read at each session: an upgrade needs no restart. */
export function readRole(tree: string, role: string): Role {
  return parseRole(readFileSync(join(tree, "config", "roles", `${role}.md`), "utf8"));
}

/** The box-wide instructions (config/agents/AGENTS.md), "" without them. */
function agentsMd(tree: string): string {
  try {
    return readFileSync(join(tree, "config", "agents", "AGENTS.md"), "utf8");
  } catch {
    return "";
  }
}

/** A subagent's model (Claude's id) and effort. */
export interface SubModel {
  model: string;
  effort?: AgentDefinition["effort"];
}

/**
 * What a session of `role` is started with: its system prompt's addition, its role's tools (`disallowed`: the tools a
 * read role goes without; `mcp`: whether the managed plugins' MCP servers run, never for triage or the explorer) and,
 * for the lead, its subagents, each on its own model (`subs`) and without the handoff and `ask_people`.
 */
export function sessionSetup(tree: string, role: string, subs: Record<"builder" | "reviewer", SubModel>): { append: string; tools: RoleTools; agents?: Record<string, AgentDefinition>; disallowed: string[]; mcp: boolean } {
  const own = readRole(tree, role);
  const md = agentsMd(tree);
  const append = md === "" ? own.prompt : `${own.prompt}\n\n${md}`;
  const disallowed = role === "explorer" ? EXPLORER_DENIED : own.tools === "read" ? WRITE_TOOLS : [];
  const mcp = own.tools !== "none" && role !== "explorer";
  if (role !== "lead") return { append, tools: own.tools, disallowed, mcp };
  const agents: Record<string, AgentDefinition> = {};
  for (const sub of ["builder", "reviewer"] as const) {
    const r = readRole(tree, sub);
    const { model, effort } = subs[sub];
    agents[sub] = { description: r.description, prompt: r.prompt, model, ...(effort !== undefined ? { effort } : {}),
      disallowedTools: [...(r.tools === "read" ? WRITE_TOOLS : []), HANDOFF_TOOL, ASK_PEOPLE_TOOL], ...(r.tools === "none" ? { tools: [] } : {}) };
  }
  return { append, tools: own.tools, agents, disallowed, mcp };
}
