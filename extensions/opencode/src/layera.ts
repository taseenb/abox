// Layer A: the admin's own OpenCode agents, commands, plugins and settings (~/.abox/opencode/), checked by `render`
// when its request carries the admin tree. A refusal names the file and the line, never a matched value.
import { normalize } from "node:path/posix";

import { field, format, isObj, type Obj, parse, stripJSONC, type Value } from "./json.ts";

export interface AdminEntry {
  // path: relative to the admin tree's root, / separated; kind: other is a link, a device or a second name of a file
  path: string;
  kind: "file" | "dir" | "other";
  content?: string;
}

export interface AdminTree {
  // root: how the problems name the tree (~/.abox/opencode or its full path)
  root: string;
  entries: AdminEntry[];
  // plugins: the recorded extensions' plugins, their names taken as abox's own are (and listed as their extension's)
  plugins?: { name: string; ext: string }[];
  // deployed: the deployed copy's files by relative path, for the listing (its rows' states compare with them)
  deployed?: Record<string, string>;
}

// AdminRow: a line of `abox harness files` (`abox opencode list`) the tree's files do not give: abox's own pieces, an
// extension's plugin, an MCP server or command of the admin's opencode.jsonc (with its state against the deployed one)
export interface AdminRow {
  kind: string;
  name: string;
  origin: string;
  state?: string;
}

// AdminAnswer: what only the harness knows of its admin tree, answered by render with the tree in the request: the
// listing's rows, the names a piece may not take by kind (refused before the editor), a hint by a word that is no kind
export interface AdminAnswer {
  rows: AdminRow[];
  reserved: Record<string, string[]>;
  hints: Record<string, string>;
}

// SecretLine: the line of the first credential-looking string in a text, 0 for none (runner/src/secretscan.ts)
export type SecretLine = (text: string) => number;

const FILE_LIMIT = 256 << 10;
const TOTAL_LIMIT = 8 << 20;
const ENTRIES_LIMIT = 4096;
const NAME = /^[a-z0-9][a-z0-9-]{0,63}$/;

const RESERVED: Record<string, string[]> = {
  agent: ["triage", "lead", "builder", "reviewer", "explorer", "ask", "title", "plan", "build", "general", "explore", "summary", "compaction"],
  plugin: ["abox-repo-env"],
};

const MANAGED = "the managed permissions apply to every agent: a piece cannot change them";
const AGENT_KEYS = ["color", "description", "disabled", "hidden", "mode", "model", "steps", "system"];
const COMMAND_KEYS = ["agent", "description", "model", "subagent", "subtask"];
const REFUSED_KEYS: Record<string, string> = {
  permission: MANAGED, permissions: MANAGED, tools: MANAGED, "allowed-tools": MANAGED,
  request: "headers to the provider would hold a token, and no file here may",
};
const CONFIG_KEYS = ["mcp", "commands", "instructions", "formatter", "lsp", "references"];
const MCP_LOCAL_KEYS = ["type", "command", "cwd", "environment", "disabled", "codemode", "timeout", "protocol"];
const MCP_REMOTE_KEYS = ["type", "url", "disabled", "codemode", "timeout", "protocol"];
const MCP_TOKEN_KEYS = ["headers", "oauth"];
const LAYOUT = "agents/NAME.md, commands/NAME.md, plugins/NAME.js or .ts, opencode.jsonc";
const INSTRUCTIONS = "a path inside ~/.abox/opencode or an https:// URL";
const KEY_LINE = /^([A-Za-z_][A-Za-z0-9_-]*):(.*)$/;

const join = (root: string, p: string) => normalize(root + "/" + p);

// checkLayerA: the admin tree's problems, none for a tree abox deploys.
export function checkLayerA(tree: AdminTree, secretLine: SecretLine): string[] {
  const problems: string[] = [];
  const files: string[] = [];
  const commands = new Set<string>();
  let config: string | undefined;
  let skillsSaid = false;
  const add = (p: string, message: string) => problems.push((p === "" ? tree.root : join(tree.root, p)) + ": " + message);
  const addLine = (p: string, line: number, message: string) => add(p, `line ${line}: ${message}`);
  const refuseSkills = () => {
    if (skillsSaid) return;
    skillsSaid = true;
    add("skills", `skills are in the box's skills store, not in OpenCode's files: abox skills add ${join(tree.root, "skills")}, then remove the folder here`);
  };
  const name = (p: string, kind: string, n: string): boolean => {
    if (!NAME.test(n)) {
      add(p, `${JSON.stringify(n)} is not a ${kind} name. A name has lowercase letters, digits and dashes, 64 at most, and starts with a letter or a digit`);
      return false;
    }
    if ((reservedNames(tree)[kind] ?? []).includes(n)) {
      add(p, `the ${kind} name ${n} is reserved by abox or OpenCode. Choose another name`);
      return false;
    }
    return true;
  };

  const frontMatter = (p: string, data: string, allowed: string[]) => {
    const lines = data.replaceAll("\r\n", "\n").split("\n");
    if ((lines[0] ?? "").replace(/[ \t]+$/, "") !== "---") return addLine(p, 1, "front matter must open with --- on the first line");
    const end = lines.findIndex((l, i) => i > 0 && l.replace(/[ \t]+$/, "") === "---");
    if (end < 0) return addLine(p, 1, "front matter is not closed with ---");
    let seenKey = false;
    for (let i = 1; i < end; i++) {
      const line = lines[i] as string;
      const trimmed = line.trim();
      if (trimmed === "" || trimmed.startsWith("#")) continue;
      // only plain `key: value` lines at the start of a line, and indented lines that continue one: YAML's other
      // spellings of a key (quoted, `key :`, a flow mapping, a merge) would carry a refused key past this check
      if (line[0] === " " || line[0] === "\t") {
        if (!seenKey) addLine(p, i + 1, "front matter must start with a key at the start of a line");
        continue;
      }
      const m = KEY_LINE.exec(line);
      const rest = m?.[2] ?? "";
      if (!m || (rest !== "" && rest[0] !== " " && rest[0] !== "\t")) {
        addLine(p, i + 1, "not a plain key: value line (quoted keys, flow mappings and other YAML forms are refused here)");
        continue;
      }
      seenKey = true;
      const key = m[1] as string;
      if (key in REFUSED_KEYS) {
        addLine(p, i + 1, `${key} is refused: ${REFUSED_KEYS[key]}`);
        continue;
      }
      if (!allowed.includes(key)) addLine(p, i + 1, `${key} is not an OpenCode 2.2 setting here (allowed: ${allowed.join(", ")})`);
    }
  };

  const file = (e: AdminEntry) => {
    const p = e.path;
    const data = e.content ?? "";
    if (Buffer.byteLength(data) > FILE_LIMIT) return add(p, `larger than ${FILE_LIMIT >> 10} KiB`);
    const line = secretLine(data);
    if (line > 0) return addLine(p, line, "looks like a credential: keep secrets out of these files");
    const parts = p.split("/");
    const [top, base] = parts;
    if (top === "skills") return refuseSkills();
    if (p === "opencode.jsonc") {
      config = data;
    } else if ((top === "agents" || top === "commands") && parts.length === 2 && base!.endsWith(".md")) {
      const n = base!.slice(0, -3);
      const kind = top === "agents" ? "agent" : "command";
      if (name(p, kind, n)) {
        if (kind === "command") commands.add(n);
        frontMatter(p, data, kind === "agent" ? AGENT_KEYS : COMMAND_KEYS);
      }
    } else if (top === "plugins" && parts.length === 2 && (base!.endsWith(".js") || base!.endsWith(".ts"))) {
      name(p, "plugin", base!.slice(0, -3));
    } else {
      return add(p, "not part of the layout: " + LAYOUT);
    }
    files.push(p);
  };

  const dir = (p: string) => {
    const parts = p.split("/");
    if (parts[0] === "skills") return refuseSkills();
    if (parts.length === 1 && (p === "agents" || p === "commands" || p === "plugins")) return;
    add(p, "not part of the layout: " + LAYOUT);
  };

  const instruction = (s: string): boolean => {
    if (s.startsWith("https://")) return s.length > "https://".length;
    if (s === "" || s.startsWith("/") || normalize(s) !== s || s.startsWith("../") || s === "..") return false;
    return files.includes(s);
  };

  const mcp = (p: string, v: Value | undefined) => {
    if (!isObj(v)) return add(p, "mcp must be an object");
    for (const k of v.keys()) if (k !== "servers" && k !== "timeout") add(p, `mcp.${k} is not allowed (only servers and timeout)`);
    if (!v.has("servers")) return;
    const servers = v.get("servers");
    if (!isObj(servers)) return add(p, "mcp.servers must be an object");
    for (const [n, srv] of servers) {
      const where = "mcp.servers." + n;
      if (!NAME.test(n)) {
        add(p, where + ": not a server name");
        continue;
      }
      if (!isObj(srv)) {
        add(p, where + " must be an object");
        continue;
      }
      let allowed: string[];
      const type = srv.get("type");
      if (type === "local") {
        allowed = MCP_LOCAL_KEYS;
        const cmd = srv.get("command");
        if (!Array.isArray(cmd) || cmd.length === 0) add(p, where + ".command must be a list: the program and its arguments");
      } else if (type === "remote") {
        allowed = MCP_REMOTE_KEYS;
        const u = srv.get("url");
        if (typeof u !== "string" || (!u.startsWith("https://") && !u.startsWith("http://"))) add(p, where + ".url must be an http:// or https:// URL");
      } else {
        add(p, where + ".type must be local or remote");
        continue;
      }
      for (const k of srv.keys()) {
        if (MCP_TOKEN_KEYS.includes(k)) add(p, `${where}.${k} is refused: it would hold the server's token, and no file here may`);
        else if (!allowed.includes(k)) add(p, `${where}.${k} is not allowed (allowed: ${allowed.join(", ")})`);
      }
    }
  };

  const checkConfig = (data: string) => {
    const p = "opencode.jsonc";
    let doc: Value;
    try {
      doc = parse(stripJSONC(data));
    } catch (e) {
      return add(p, "not valid JSONC: " + (e as Error).message);
    }
    if (!isObj(doc)) return add(p, "must be an object");
    const o: Obj = doc;
    for (const k of o.keys()) {
      if (k === "command") add(p, "command is OpenCode's deprecated spelling: use commands");
      else if (!CONFIG_KEYS.includes(k)) add(p, `${k} is not allowed here (only ${CONFIG_KEYS.join(", ")})`);
    }
    if (o.has("mcp")) mcp(p, o.get("mcp"));
    if (o.has("commands")) {
      const cmds = o.get("commands");
      if (!isObj(cmds)) add(p, "commands must be an object");
      else {
        for (const n of cmds.keys()) {
          if (!NAME.test(n)) add(p, `commands.${n}: not a command name`);
          else if (commands.has(n)) add(p, `commands.${n}: also commands/${n}.md; keep one`);
        }
      }
    }
    if (o.has("instructions")) {
      const list = field(o, "instructions");
      if (!Array.isArray(list)) add(p, "instructions must be a list of paths or URLs");
      else {
        list.forEach((item, i) => {
          if (!instruction(typeof item === "string" ? item : "")) add(p, `instructions[${i}]: must be ${INSTRUCTIONS}`);
        });
      }
    }
  };

  if (tree.entries.length > ENTRIES_LIMIT) {
    add("", `more than ${ENTRIES_LIMIT} files and directories`);
    return problems;
  }
  let total = 0;
  for (const e of tree.entries) {
    if (e.kind === "dir") dir(e.path);
    else if (e.kind === "file") {
      total += Buffer.byteLength(e.content ?? "");
      file(e);
    } else add(e.path, "only plain files and directories are allowed. A link, a device or a second name of a file is refused");
  }
  if (total > TOTAL_LIMIT) add("", `larger than ${TOTAL_LIMIT >> 20} MiB in all`);
  if (config !== undefined) checkConfig(config);
  return problems;
}

// reservedNames: the names a piece may not take, by kind: abox's and OpenCode's, and the recorded extensions' plugins.
function reservedNames(tree: AdminTree): Record<string, string[]> {
  return { agent: [...(RESERVED.agent ?? [])], plugin: [...(RESERVED.plugin ?? []), ...(tree.plugins ?? []).map((p) => p.name)] };
}

const SKILL_HINT = "skills are in the box's skills store, not in OpenCode's files: abox skills add|remove|list";

// adminAnswer: the listing's rows (each with its state against the deployed layer A's), the reserved names, the hints.
export function adminAnswer(tree: AdminTree, deployed: Record<string, string>, roles: string[]): AdminAnswer {
  const rows: AdminRow[] = roles.map((r) => ({ kind: "agent", name: r, origin: "abox" }));
  rows.push({ kind: "plugin", name: RESERVED.plugin?.[0] ?? "", origin: "abox" });
  for (const p of tree.plugins ?? []) rows.push({ kind: "plugin", name: p.name, origin: p.ext });
  const source = tree.entries.find((e) => e.path === "opencode.jsonc" && e.kind === "file")?.content;
  const src = settings(source), dep = settings(deployed["opencode.jsonc"]);
  for (const key of [...new Set([...src.keys(), ...dep.keys()])]) {
    const [kind, name] = key.split("\0") as [string, string];
    const a = src.get(key), b = dep.get(key);
    const state = b === undefined ? "not applied (new)" : a === undefined ? "not applied (removed)" : a !== b ? "not applied (changed)" : "applied";
    rows.push({ kind, name, origin: "you", state });
  }
  return { rows, reserved: reservedNames(tree), hints: { skill: SKILL_HINT } };
}

// settings: opencode.jsonc's MCP servers and commands, each one's value as text, by kind and name (none when it is
// not a JSONC object: the check says so)
function settings(text: string | undefined): Map<string, string> {
  const out = new Map<string, string>();
  if (text === undefined) return out;
  let doc: Value;
  try {
    doc = parse(stripJSONC(text));
  } catch {
    return out;
  }
  for (const [kind, v] of [["mcp", field(field(doc, "mcp"), "servers")], ["command", field(doc, "commands")]] as const) {
    if (!isObj(v)) continue;
    for (const [name, value] of v) out.set(kind + "\0" + name, format(value));
  }
  return out;
}
