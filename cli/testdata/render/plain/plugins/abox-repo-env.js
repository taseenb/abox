// abox-repo-env: abox's OpenCode plugin. Before OpenCode starts a shell command, it removes from the command's
// environment what the server has and no agent's command needs (every model provider's key, under provider-env's
// variable names; the server's password; its credentials directory), then adds the environment of the repository whose
// working tree the command runs in: the values `abox secret` set for it (a placeholder for each secret), the secrets
// proxy's variables when the box has a secret, and the tree's slot as ABOX_SLOT. A command outside a repository's tree
// gets none of them; a project's member folder (`project.NAME[@k]/DIR`, a worktree of its repository's clone, named by
// its `.git` file) gets its repository's, with ABOX_SLOT 4 + k. The files are read at each command, so a change needs no
// restart. Written by `abox config sync` (root's, read-only), which fills in the paths below. Its only export is the
// plugin: a loader may take any exported function for one. Not covered: a command that reads the server process's own
// environment (/proc/<pid>/environ, the same account) still finds the keys (docs/security.md).
//
// It also gives a run's model override to the builders its lead starts (never the reviewer): the extension records
// the lead's session and the model (`abox-run-models.json` beside OpenCode's database, src/runmodels.ts), and a
// builder's `subagent` call of that session that names no model gets it, over the agent file's pinned one.
//
// And abox's handoff: the extension writes each lead session's point, the core's ask and the last
// session (`abox-handoff.json` beside OpenCode's database, src/handoff.ts), read at each tool call. The context is
// the session's last step's input plus cache tokens (OpenCode's `session.step.ended` events), and a session with a
// parent (`session.created`) is a subagent's. After the lead's tool call, past the point or asked, the reminder is
// added to the call's result, again once the context has grown by 30k tokens; a new ask reminds at once; none after
// an accepted handoff. Its handoff call is refused before it runs when it comes from a subagent, from a session that
// does not hand off, or below the point with no ask; abox's MCP server checks the fields. The agents can rewrite the
// file, as they can the run models' (one account): it widens nothing (docs/security.md).
//
// And the lead's `ask_people` call: refused before it runs when it comes from a subagent, while the core
// asked a handoff (its questions go in the handoff), a second time in a session, or with no question rounds
// left (the file's `rounds`); abox's MCP server checks the questions. Once it is
// accepted the session counts as asked (`answers`): the reminder comes after the next call, and the handoff goes on
// below the point. The extension reads the questions back from the session's messages (src/handoff.ts).
import { readFileSync, realpathSync } from "node:fs";
import { dirname, isAbsolute, join, relative, resolve, sep } from "node:path";

const WORKSPACE = "<ROOT>/home/abox-agent/workspace";
// the person's server's copy: WORKSPACE is the person's folders (~/work), where a project's member is a clone and no
// folder has a slot
const PERSON = false;
const REPO_ENV_DIR = "<ROOT>/etc/abox/repo-env";
const PROXY_ENV_FILE = "<ROOT>/etc/abox/proxy/env";
const PROVIDER_ENV_FILE = "<ROOT>/etc/abox/provider-env";
// what the server has and no agent's command needs, whatever provider-env says
const SERVER_ONLY = ["OPENCODE_SERVER_PASSWORD", "OPENCODE_PASSWORD", "CREDENTIALS_DIRECTORY"];

const NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;
// a working tree's directory, as agentd names it: <owner>__<repo>@k for slot k (0 to 3); a bare <owner>__<repo> is
// the repository's clone, read as slot 0
const TREE = /^([A-Za-z0-9.-]+__[A-Za-z0-9._-]+)(?:@([0-3]))?$/;
// a project's slot (project.NAME@k; the person's folder is a bare project.NAME) and a member's folder in it
const PROJECT_SLOT = /^project\.[a-z][a-z0-9-]{1,31}(?:@([0-3]))?$/;
const MEMBER = /^[A-Za-z0-9_.-]+$/;
const GITDIR = /^gitdir: (.+)\n?$/;
const ORIGIN = /^\[remote "origin"\]\n(?:[ \t]+.*\n)*?[ \t]+url = http:\/\/127\.0\.0\.1:\d+\/([A-Za-z0-9.-]+)\/([A-Za-z0-9._-]+)\.git$/m;

/** `NAME=value` lines (abox writes them: no quotes, comments start with #); a missing file is empty. */
function readEnv(file) {
  let text;
  try {
    text = readFileSync(file, "utf8");
  } catch {
    return {};
  }
  const out = {};
  for (const line of text.split("\n")) {
    if (line === "" || line.startsWith("#")) continue;
    const at = line.indexOf("=");
    if (at <= 0) continue;
    const name = line.slice(0, at);
    if (NAME.test(name)) out[name] = line.slice(at + 1);
  }
  return out;
}

/** The repository's tree and slot a directory is in (`acme__web` and "2" for `<workspace>/acme__web@2/src`), or null. */
function treeOf(cwd) {
  if (typeof cwd !== "string" || cwd === "") return null;
  const rel = relative(WORKSPACE, resolve(cwd));
  if (rel === "" || isAbsolute(rel) || rel === ".." || rel.startsWith(`..${sep}`)) return null;
  const [first = "", dir] = rel.split(sep);
  const project = PROJECT_SLOT.exec(first);
  if (project) return PERSON ? cloneOf(first, dir) : memberOf(first, dir, project[1]);
  const match = TREE.exec(first);
  return match ? { tree: match[1], slot: match[2] ?? "0" } : null;
}

/** The person's member folder's repository: its clone's origin at abox's git gateway names it. */
function cloneOf(project, dir) {
  if (!dir || !MEMBER.test(dir) || dir === "." || dir === "..") return null;
  let origin;
  try {
    origin = ORIGIN.exec(readFileSync(join(WORKSPACE, project, dir, ".git", "config"), "utf8"));
  } catch {
    return null;
  }
  return origin ? { tree: `${origin[1]}__${origin[2]}` } : null;
}

/** A member folder's repository (the clone its `.git` names, directly under the workspace) and ABOX_SLOT 4 + k. */
function memberOf(slotDir, dir, k) {
  if (!dir || !MEMBER.test(dir) || dir === "." || dir === ".." || dir.toLowerCase() === "scratch") return null;
  let gitdir;
  try {
    gitdir = GITDIR.exec(readFileSync(join(WORKSPACE, slotDir, dir, ".git"), "utf8"))?.[1] ?? "";
  } catch {
    return null;
  }
  for (const root of new Set([resolve(WORKSPACE), realpathSync(WORKSPACE)])) {
    if (!gitdir.startsWith(`${root}/`)) continue;
    const parts = gitdir.slice(root.length + 1).split("/");
    const tree = TREE.exec(parts[0] ?? "");
    if (parts.length !== 4 || parts[1] !== ".git" || parts[2] !== "worktrees" || !tree || tree[2] !== undefined) return null;
    return { tree: tree[1], slot: String(4 + Number(k ?? "0")) };
  }
  return null;
}

/** The provider keys' variable names: the first word of each provider-env line (`NAME credential`, or `NAME`). */
function providerNames() {
  let text;
  try {
    text = readFileSync(PROVIDER_ENV_FILE, "utf8");
  } catch {
    return [];
  }
  const out = [];
  for (const line of text.split("\n")) {
    const name = line.trim().split(/\s+/)[0];
    if (name && NAME.test(name)) out.push(name);
  }
  return out;
}

/** Removes the provider keys and the server's own secrets from a command's environment. */
function strip(env) {
  for (const name of [...SERVER_ONLY, ...providerNames()]) delete env[name];
}

/** What a command run in `cwd` gets added to its environment. */
function repoEnvFor(cwd) {
  const found = treeOf(cwd);
  if (found === null) return {};
  return { ...readEnv(`${REPO_ENV_DIR}/${found.tree}.env`), ...readEnv(PROXY_ENV_FILE), ...(PERSON ? {} : { ABOX_SLOT: found.slot }) };
}

/** The run's model for a `subagent` call of `session`, from the extension's file; null when none. */
function runModelOf(session) {
  const db = process.env.OPENCODE_DB;
  if (!db || typeof session !== "string") return null;
  try {
    const model = JSON.parse(readFileSync(join(dirname(db), "abox-run-models.json"), "utf8"))[session];
    return typeof model === "string" && model !== "" ? model : null;
  } catch {
    return null;
  }
}

const HANDOFF_TOOL = "abox_handoff";
const ASK_PEOPLE_TOOL = "abox_ask_people";
const REPEAT_TOKENS = 30000;
// agent-harness@1's MIN_SESSION_TOKENS: the point counts only this far past the session's first read
const MIN_SESSION_TOKENS = 20000;
// the lead's every tool call after its accepted handoff
const HANDED_OFF = "You handed off. End your turn now.";
const ASKED = {
  pause: "A person paused this task.",
  budget: "This task reached its budget.",
  limit: "This is the task's last session.",
  answers: "You asked the people. Call `handoff` with your work so far, then end your turn.",
  confirm: "A person changed a decision. Settle your work and call `handoff`; abox continues after the change is confirmed.",
};
// the asks whose words already say what to do (no "Hand off now:")
const SAYS_HOW = new Set(["answers", "confirm"]);
const KEPT_SESSIONS = 1024;
// what the events and the calls taught about each session: {tokens, base, parent, ask, remindedAt, accepted, asked}
const sessions = new Map();

function stateOf(id) {
  let state = sessions.get(id);
  if (state === undefined) {
    state = { tokens: 0 };
    sessions.set(id, state);
    if (sessions.size > KEPT_SESSIONS) sessions.delete(sessions.keys().next().value);
  }
  return state;
}

/** The session's handoff settings from the extension's file ({point?, rounds?, ask?, last?}); null when none. */
function handoffOf(session) {
  const db = process.env.OPENCODE_DB;
  if (!db || typeof session !== "string") return null;
  try {
    const entry = JSON.parse(readFileSync(join(dirname(db), "abox-handoff.json"), "utf8"))[session];
    if (entry === null || typeof entry !== "object") return null;
    return {
      point: Number.isSafeInteger(entry.point) && entry.point > 0 ? entry.point : undefined,
      rounds: Number.isSafeInteger(entry.rounds) && entry.rounds > 0 ? entry.rounds : undefined,
      ask: Object.hasOwn(ASKED, entry.ask) ? entry.ask : undefined,
      last: entry.last === true,
    };
  } catch {
    return null;
  }
}

/** The settings with the plugin's own: a lead that asked the people counts as asked (`answers`) when the core asked nothing. */
function entryOf(session, state) {
  const entry = handoffOf(session);
  return state.asked && entry?.ask === undefined ? { last: false, ...(entry ?? {}), ask: "answers" } : entry;
}

/** What OpenCode's events say: a session's parent, and its context at each step's end. */
function learn(event) {
  const data = event && typeof event.data === "object" && event.data !== null ? event.data : null;
  if (data === null || typeof data.sessionID !== "string") return;
  if (event.type === "session.deleted") return void sessions.delete(data.sessionID);
  if (event.type === "session.created" && typeof data.parentID === "string") stateOf(data.sessionID).parent = data.parentID;
  if (event.type === "session.step.ended" && data.tokens && typeof data.tokens === "object") {
    const n = (v) => (typeof v === "number" && Number.isFinite(v) ? v : 0);
    const cache = data.tokens.cache && typeof data.tokens.cache === "object" ? data.tokens.cache : {};
    const state = stateOf(data.sessionID);
    state.tokens = n(data.tokens.input) + n(cache.read) + n(cache.write);
    state.base ??= state.tokens;
  }
}

const k = (tokens) => `${Math.round(tokens / 1000)}k`;
// the point, and at least MIN_SESSION_TOKENS past the session's first read
const pointOf = (entry, state) => Math.max(entry.point ?? 0, (state.base ?? 0) + MIN_SESSION_TOKENS);
const due = (entry, state) => entry.ask !== undefined || (entry.point !== undefined && state.tokens >= pointOf(entry, state));

/** abox's reminder: why (the ask, or the context past the point), then the three steps. */
function reminderText(entry, tokens) {
  const why = entry.ask !== undefined ? ASKED[entry.ask] : `The context is at ${k(tokens)} tokens (the handoff point is ${k(entry.point ?? 0)}).`;
  const lastly = entry.last && entry.ask !== "limit" ? ` ${ASKED.limit}` : "";
  return [
    `[abox] ${why}${lastly}${SAYS_HOW.has(entry.ask) ? "" : " Hand off now:"}`,
    "1. Settle the task: wait for running subagents, and stop any that has run more than 5 minutes. " +
      "Finish the file you are in the middle of. Unfinished work is fine: list it.",
    "2. Call the handoff tool with the fields.",
    "3. When it answers Accepted, end your turn.",
  ].join("\n");
}

/** The lead's handoff call, before it runs: throws the reason it is refused (the model reads it). */
function checkHandoffCall(session) {
  const state = stateOf(session);
  if (state.parent !== undefined) throw new Error("Only the lead can hand off. Report back to it instead.");
  const entry = entryOf(session, state);
  if (entry === null || (entry.point === undefined && entry.ask === undefined)) throw new Error("This session does not hand off. Keep working.");
  if (!due(entry, state)) throw new Error(`Not yet: the context is at ${k(state.tokens)} of ${k(pointOf(entry, state))}. Keep working. A reminder will say when.`);
}

/** The lead's ask_people call, before it runs: throws the reason it is refused. */
function checkAskCall(session) {
  const state = stateOf(session);
  if (state.parent !== undefined) throw new Error("Only the lead can ask the people. Report the question to the lead.");
  const entry = handoffOf(session);
  // the core asked a handoff (a pause, a budget, a confirmation) or marked the task's last session
  // (`last`, in the limit's words): agentd would drop the questions, so they go in the handoff; "Hand off
  // now." only when the session is due, below its point the last session keeps working
  const core = entry?.ask !== undefined && entry.ask !== "answers" ? entry.ask : entry?.last ? "limit" : undefined;
  if (core !== undefined) {
    const how = SAYS_HOW.has(core) ? " Put" : due(entryOf(session, state), state) ? " Hand off now. Put" : " Keep working, and when you hand off, put";
    throw new Error(`${ASKED[core]}${how} your questions in the handoff's \`questions\`.`);
  }
  if (state.asked || entry?.ask === "answers") throw new Error("You asked already. Call `handoff` now.");
  if (entry?.rounds === undefined) {
    throw new Error("This task has no question rounds left. Decide yourself, and record the decision in your handoff.");
  }
}

const textOf = (result) =>
  typeof result?.content === "string" ? result.content : Array.isArray(result?.content) ? result.content.map((c) => c?.text ?? "").join("\n") : "";

/** After a tool call: the handoff call's answer, or the reminder added to the lead's result when it is due. */
function afterCall(inv) {
  if (typeof inv.sessionID !== "string") return;
  const state = stateOf(inv.sessionID);
  if (inv.tool === HANDOFF_TOOL || inv.tool === ASK_PEOPLE_TOOL) {
    const accepted = inv.status === "completed" && textOf(inv.result).startsWith("Accepted");
    if (accepted && state.parent === undefined) state[inv.tool === HANDOFF_TOOL ? "accepted" : "asked"] = true;
    return;
  }
  if (state.parent !== undefined || state.accepted || inv.status !== "completed") return;
  const entry = entryOf(inv.sessionID, state);
  if (entry === null) return;
  // a new ask reminds at once
  if (entry.ask !== state.ask) {
    state.ask = entry.ask;
    if (entry.ask !== undefined) delete state.remindedAt;
  }
  if (!due(entry, state)) return;
  if (state.remindedAt !== undefined && state.tokens < state.remindedAt + REPEAT_TOKENS) return;
  const content = inv.result?.content;
  // a result with structured output alone keeps it: the reminder comes after the next call
  if (content === undefined && inv.result?.output !== undefined) return;
  state.remindedAt = state.tokens;
  const text = reminderText(entry, state.tokens);
  inv.result = {
    ...inv.result,
    content: typeof content === "string" ? `${content}\n\n${text}` : [...(Array.isArray(content) ? content : []), { type: "text", text }],
  };
}

export default {
  id: "abox-repo-env",
  setup: async (ctx) => {
    if (ctx.tool && typeof ctx.tool.hook === "function") {
      await ctx.tool.hook("execute.before", (inv) => {
        // a lead that handed off calls no other tool; its subagents go on
        const state = inv && typeof inv.sessionID === "string" ? sessions.get(inv.sessionID) : undefined;
        if (state?.accepted && state.parent === undefined) throw new Error(HANDED_OFF);
        if (inv && inv.tool === HANDOFF_TOOL) return checkHandoffCall(inv.sessionID);
        if (inv && inv.tool === ASK_PEOPLE_TOOL) return checkAskCall(inv.sessionID);
        if (!inv || inv.tool !== "subagent" || typeof inv.input !== "object" || inv.input === null) return;
        // the lead and its builders; the independent reviewer keeps its configured model
        if (inv.input.agent !== "builder") return;
        if (typeof inv.input.model === "string" && inv.input.model !== "") return;
        const model = runModelOf(inv.sessionID);
        if (model !== null) inv.input = { ...inv.input, model };
      });
      await ctx.tool.hook("execute.after", (inv) => {
        if (inv) afterCall(inv);
      });
    }
    let stop;
    if (ctx.event && typeof ctx.event.subscribe === "function") {
      const events = new AbortController();
      stop = () => events.abort();
      void (async () => {
        for await (const event of ctx.event.subscribe({ signal: events.signal })) learn(event);
      })().catch(() => {
        // no context from here on: the point's reminder waits; an ask still reminds
      });
    }
    await ctx.shell.hook("create.before", (inv) => {
      if (!inv || typeof inv.env !== "object" || inv.env === null) return;
      // first, and on its own: a failure to read the repository's values below cannot leave a key in
      strip(inv.env);
      try {
        Object.assign(inv.env, repoEnvFor(inv.cwd));
      } catch {
        // the command runs without the repository's values: a client that needs one fails closed
      }
    });
    return stop;
  },
};
