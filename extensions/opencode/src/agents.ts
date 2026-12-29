// The OpenCode agent files, rendered from the core's roles: `---`, the role's description, the extension's front matter
// (config/agents/ROLE.md), `---`, then the prompt (or an override's body). cli/testdata/render holds the bytes.
// A role's `tools` (read, write or none) is checked, not written: the extension's front matter holds the permissions
// (triage, `none`, denies every action). Beside them the ask's agent (config/agents/ask.md, written as it is): not a
// role, every action denied.

/** The agent of agent-harness@1's `ask` sessions (src/ask.ts); a name layer A may not take (layera.ts). */
export const ASK_AGENT = "ask";

function split(file: string): { front: string[]; body: string } | null {
  if (!file.startsWith("---\n")) return null;
  const end = file.indexOf("\n---\n", 3);
  if (end < 0) return null;
  return { front: file.slice(4, end + 1).split("\n").slice(0, -1), body: file.slice(end + 5) };
}

export function renderAgent(roleFile: string, agentFront: string, body?: string): string {
  const role = split(roleFile);
  const own = agentFront === "---\n---\n" ? { front: [], body: "" } : split(agentFront);
  if (!role || !own) throw new Error("a role and its agent front matter start with front matter (---)");
  const value = (key: string) => role.front.find((l) => l.startsWith(`${key}: `))?.slice(key.length + 2);
  const description = value("description");
  if (!description) throw new Error("the role has no description");
  if (!["read", "write", "none"].includes(value("tools") ?? "")) throw new Error("the role's tools must be read, write or none");
  return ["---", `description: ${description}`, ...own.front, "---", ""].join("\n") + (body ?? role.body);
}
