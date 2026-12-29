// The OpenCode client the service (server.ts) drives. The box runs no npm for an extension: the client is pinned in
// extension.json's packages.npm (/opt/abox/opencode/client/) and loaded by its absolute path; client.ts holds its types.
import { pathToFileURL } from "node:url";

import type {
  ClientModule,
  ModelInfo,
  OpenCodeClient,
  PermissionRequest,
  SessionInfo,
  SessionMessageAssistant,
  SessionMessageIdle,
  SessionMessageInfo,
} from "./client.ts";
import type { RunCost, SessionCost } from "../contracts/agent-harness@1/types.ts";
import { treeActivity } from "./activity.ts";
import { HARNESS_CALL_MS, WAKE_TEXT, boundText, modelString, type ModelRef, type RoleModels, ROLES } from "./refs.ts";

export type { OpenCodeClient };

interface ServerCheck {
  version: string;
  pid: number;
  model: ModelRef;
}

interface SessionOptions {
  agent: string;
  directory: string;
  title: string;
  model: ModelRef;
  parentID?: string;
}

/** Every call to the OpenCode server is short (a prompt only queues its message): one bound for all. */
const OPENCODE_CALL_MS = HARNESS_CALL_MS;

/** `fetch` bounded at `timeoutMs`, body included: a server that never answers is an error naming the call, never a hang. */
function boundedFetch(timeoutMs: number): typeof globalThis.fetch {
  return async (input, init) => {
    const timeout = AbortSignal.timeout(timeoutMs);
    const signal = init?.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
    const url = new URL(input instanceof Request ? input.url : String(input));
    const call = `${init?.method ?? (input instanceof Request ? input.method : "GET")} ${url.pathname}`;
    try {
      const response = await fetch(input, { ...init, signal });
      const body = await response.arrayBuffer();
      const empty = [101, 204, 205, 304].includes(response.status);
      return new Response(empty ? null : body, { status: response.status, statusText: response.statusText, headers: response.headers });
    } catch (error) {
      if (timeout.aborted) throw new Error(`OpenCode did not answer ${call} within ${boundText(timeoutMs)}`);
      throw error;
    }
  };
}

/** The client's promise entry where the box unpacks its packages.npm pin. */
export const CLIENT_MODULE = "/opt/abox/opencode/client/dist/promise/index.js";

/** The client's module by its absolute path: OPENCODE_CLIENT_MODULE (a test's copy), else the box's pin. */
export async function loadClient(path = process.env.OPENCODE_CLIENT_MODULE || CLIENT_MODULE): Promise<ClientModule> {
  const loaded = (await import(pathToFileURL(path).href)) as Partial<ClientModule>;
  if (typeof loaded.OpenCode?.make !== "function") throw new Error(`${path} exports no OpenCode.make`);
  return loaded as ClientModule;
}

/** The daemon authenticates with Basic auth and never exposes the password to an agent child. */
export function makeClient(
  { OpenCode }: ClientModule,
  baseUrl: string,
  password: string,
  options: { timeoutMs?: number } = {},
): OpenCodeClient {
  const authorization = `Basic ${Buffer.from(`opencode:${password}`).toString("base64")}`;
  return OpenCode.make({ baseUrl, headers: { authorization }, fetch: boundedFetch(options.timeoutMs ?? OPENCODE_CALL_MS) });
}

function parseServerVersion(version: string): { major: number; minor: number; patch: number } | null {
  const match = /^(\d+)\.(\d+)\.(\d+)/.exec(version.trim());
  if (!match) return null;
  return { major: Number(match[1]), minor: Number(match[2]), patch: Number(match[3]) };
}

export function isCompatibleVersion(version: string): boolean {
  const parsed = parseServerVersion(version);
  if (!parsed) return false;
  return parsed.major === 2 && parsed.minor === 4;
}

/** The server is fine but cannot use the configured model: the box stays up and says so. */
export class ModelUnusableError extends Error {
  /** "variant": every failure is a configured `#variant` the server's model does not offer (no key fixes it). */
  readonly reason?: "variant";
  constructor(message: string, reason?: "variant") {
    super(message);
    this.name = "ModelUnusableError";
    if (reason) this.reason = reason;
  }
}

const variantsOf = (model: ModelInfo): string[] => (model.variants ?? []).map((variant) => variant.id);

function variantProblem(ref: ModelRef, model: ModelInfo): string | null {
  if (ref.variant === undefined) return null;
  const offered = variantsOf(model);
  if (offered.includes(ref.variant)) return null;
  // an empty list is refused, not assumed: the server must say the variant exists
  return offered.length === 0
    ? `has no variant ${ref.variant} on the server (it has no variants)`
    : `has no variant ${ref.variant} on the server (its variants: ${offered.join(", ")})`;
}

/** Why the server cannot run `ref` by its model list (not enabled, or without the `#variant`), null when it can. */
export function listedProblem(listed: { data: ModelInfo[] }, ref: ModelRef): { detail: string; cause?: "variant" } | null {
  const entry = listed.data.find((m) => m.enabled !== false && m.providerID === ref.providerID && m.id === ref.id);
  if (!entry) return { detail: `${ref.providerID}/${ref.id} is not enabled on the server` };
  if (ref.variant !== undefined && !variantsOf(entry).includes(ref.variant)) return { detail: `has no variant ${ref.variant} on the server`, cause: "variant" };
  return null;
}

async function checkServerVersion(client: OpenCodeClient): Promise<{ version: string; pid: number; instance: string }> {
  const info = await client.server.info();
  if (!isCompatibleVersion(info.version)) {
    throw new Error(
      `OpenCode server ${info.version} is not compatible; abox requires 2.4.0 or a compatible 2.4.x`,
    );
  }
  return { version: info.version, pid: info.pid, instance: String(info.pid) };
}

/** How long agentd waits for a location's plugins to settle, and how often it asks. */
export const PLUGIN_WAIT_MS = 10_000;
const PLUGIN_ASK_MS = 25;

/**
 * OpenCode's plugins settle per location as one batch: until then `plugin.list` is empty and the location answers with
 * no default model and empty model lists (after every restart too). Like OpenCode's own clients, agentd waits for
 * `plugin.list` to list something (default location for the model check; a session's before its first prompt, or a
 * plugin's prompt hook would miss it). True when it listed within `limitMs`.
 */
export async function awaitPlugins(
  client: OpenCodeClient,
  directory?: string,
  limitMs = PLUGIN_WAIT_MS,
  everyMs = PLUGIN_ASK_MS,
): Promise<boolean> {
  const deadline = Date.now() + limitMs;
  const at = directory === undefined ? {} : { location: { directory } };
  for (;;) {
    if ((await client.plugin.list(at)).data.length > 0) return true;
    if (Date.now() >= deadline) return false;
    await new Promise((resolve) => setTimeout(resolve, everyMs));
  }
}

/** The model check is not cosmetic: with a missing credential `model.default()` silently returns an `opencode/*` free model. */
export async function checkServer(
  client: OpenCodeClient,
  expectedModel: ModelRef,
  roleModels?: RoleModels,
  smallModel?: ModelRef | null,
): Promise<ServerCheck> {
  const info = await checkServerVersion(client);
  await awaitPlugins(client);

  const resolved = await client.model.default({});
  const actual: ModelInfo | null = resolved.data;
  if (!actual || actual.providerID !== expectedModel.providerID || actual.id !== expectedModel.id) {
    const got = actual ? `${actual.providerID}/${actual.id}` : "none";
    const hint =
      actual && actual.providerID === "opencode" && expectedModel.providerID !== "opencode"
        ? " (the server fell back to a free model; check the model credential)"
        : "";
    throw new ModelUnusableError(
      `model mismatch: configured ${expectedModel.providerID}/${expectedModel.id}, resolved ${got}${hint}`,
    );
  }
  const variant = variantProblem(expectedModel, actual);
  if (variant) throw new ModelUnusableError(`model ${actual.providerID}/${actual.id} ${variant}`, "variant");

  if (roleModels) await checkRoleModels(client, expectedModel, roleModels, smallModel ?? null);

  return { version: info.version, pid: info.pid, model: { providerID: actual.providerID, id: actual.id } };
}

const sameModel = (a: ModelRef, b: ModelRef): boolean =>
  a.providerID === b.providerID && a.id === b.id && a.variant === b.variant;

/** `model.list` returns only credential-activated models, so a model the credential does not cover is absent. */
async function checkRoleModels(
  client: OpenCodeClient,
  defaultModel: ModelRef,
  roleModels: RoleModels,
  smallModel: ModelRef | null,
): Promise<void> {
  const overridden = ROLES.filter((role) => !sameModel(roleModels[role], defaultModel));
  const small = smallModel?.variant !== undefined ? smallModel : null;
  if (overridden.length === 0 && !small) return;

  const listed = await client.model.list({});
  const entryOf = (ref: ModelRef): ModelInfo | undefined =>
    listed.data.find((entry) => entry.enabled !== false && entry.providerID === ref.providerID && entry.id === ref.id);

  const failures: string[] = [];
  let variantsOnly = true;
  for (const role of overridden) {
    const ref = roleModels[role];
    const entry = entryOf(ref);
    if (!entry) {
      variantsOnly = false;
      failures.push(
        `model for role \`${role}\` not usable: ${ref.providerID}/${ref.id} is not enabled on the server ` +
          "(check the model id and that the credential covers it)",
      );
      continue;
    }
    const variant = variantProblem(ref, entry);
    if (variant) failures.push(`model for role \`${role}\` not usable: ${modelString(ref)}: the model ${variant}`);
  }
  if (small) {
    const entry = entryOf(small);
    const variant = entry ? variantProblem(small, entry) : null;
    if (variant) failures.push(`the small model ${modelString(small)} is not usable: the model ${variant}`);
  }
  if (failures.length > 0) throw new ModelUnusableError(failures.join("; "), variantsOnly ? "variant" : undefined);
}

export async function createSession(
  client: OpenCodeClient,
  options: SessionOptions,
): Promise<SessionInfo> {
  return client.session.create({
    ...(options.parentID === undefined ? {} : { parentID: options.parentID }),
    agent: options.agent,
    title: options.title,
    location: { directory: options.directory },
    // Always pass the model: a missing credential can silently change the server's default.
    model: options.model,
  });
}

/** The `time.idle` to compare against when this turn completes. Capture before prompting. */
export async function baselineIdle(client: OpenCodeClient, sessionID: string): Promise<number> {
  const info = await client.session.get({ sessionID });
  return info.time.idle ?? 0;
}

export async function getSession(client: OpenCodeClient, sessionID: string): Promise<SessionInfo> {
  return client.session.get({ sessionID });
}

/** Always pass `delivery` explicitly, so what a prompt does never depends on a server default. */
async function prompt(
  client: OpenCodeClient,
  sessionID: string,
  text: string,
  delivery: "queue" | "steer",
): Promise<void> {
  await client.session.prompt({ sessionID, text, delivery });
}

// Delivered as `steer`, never `queue`: a prompt-admission plugin (Hindsight) adds a `synthetic` block first, and a
// `queue` item would wait for that step, reaching the model a step late.
export async function firstPrompt(client: OpenCodeClient, sessionID: string, text: string): Promise<void> {
  await prompt(client, sessionID, text, "steer");
}

export async function steer(
  client: OpenCodeClient,
  sessionID: string,
  text: string,
): Promise<void> {
  await prompt(client, sessionID, text, "steer");
}

export async function context(
  client: OpenCodeClient,
  sessionID: string,
): Promise<SessionMessageInfo[]> {
  return client.session.context({ sessionID });
}

export const MESSAGE_PAGE_LIMIT = 200;
export const MESSAGE_PAGES_MAX = 50;

/** One page of a session's messages and the cursor that fetched it (none: the first page, asked with `order: "asc"`). */
interface MessagePage {
  from?: string;
  messages: SessionMessageInfo[];
}

// The first call must pass `order: "asc"`; later pages only `cursor` and `limit` (`cursor` with `order` is
// `InvalidCursorError`). A page with messages still carries `cursor.next`: stop on an empty page. With
// `from` the walk starts at that cursor's page. Only pages with messages are answered.
export async function messages(client: OpenCodeClient, sessionID: string, from?: string): Promise<MessagePage[]> {
  const pages: MessagePage[] = [];
  let cursor = from;
  for (let page = 0; page < MESSAGE_PAGES_MAX; page += 1) {
    const listed = await messagePage(client, sessionID, cursor);
    if (listed.messages.length === 0) break;
    pages.push({ ...(cursor === undefined ? {} : { from: cursor }), messages: listed.messages });
    if (!listed.next) break;
    cursor = listed.next;
  }
  return pages;
}

/** One page of `messages`' walk: from the cursor `from` (none: the first page, oldest first), and the next cursor. */
export async function messagePage(
  client: OpenCodeClient,
  sessionID: string,
  from?: string,
): Promise<{ messages: SessionMessageInfo[]; next: string | null }> {
  const listed = await client.message.list(
    from === undefined ? { sessionID, order: "asc", limit: MESSAGE_PAGE_LIMIT } : { sessionID, cursor: from, limit: MESSAGE_PAGE_LIMIT },
  );
  return { messages: listed.data, next: listed.data.length === 0 ? null : (listed.cursor?.next ?? null) };
}

export async function interrupt(
  client: OpenCodeClient,
  sessionID: string,
): Promise<boolean> {
  const result = await client.session.interrupt({ sessionID });
  return result.interrupted;
}

/** Wake an orphaned turn after a server restart: a plain `opencode serve` does not install restart continuity. */
export async function wakeSession(client: OpenCodeClient, sessionID: string, text = WAKE_TEXT): Promise<void> {
  await client.session.synthetic({
    sessionID,
    text,
    description: "Continuing after restart",
    resume: true,
  });
}

export async function pendingPermissions(
  client: OpenCodeClient,
  sessionID: string,
): Promise<PermissionRequest[]> {
  return client.permission.list({ sessionID });
}

/** Reject with a message: `reply` with `decision: "reject"` and none permanently wedges the session. */
export async function rejectPendingPermissions(
  client: OpenCodeClient,
  sessionID: string,
  message = "abox runs headless",
): Promise<PermissionRequest[]> {
  if (!message.trim()) throw new Error("refusing to reject a permission without a message");
  const requests = await pendingPermissions(client, sessionID);
  for (const request of requests) {
    await client.permission.reply({
      sessionID,
      requestID: request.id,
      decision: "reject",
      message,
    });
  }
  return requests;
}

export function isComplete(info: SessionInfo, baseline: number): boolean {
  return info.outcome !== undefined && (info.time.idle ?? 0) > baseline && !isBusy(info); // a woken session keeps both
}

export function finalText(messages: SessionMessageInfo[]): string {
  const assistants = messages.filter(
    (message): message is SessionMessageAssistant => message.type === "assistant",
  );
  const last = assistants.at(-1);
  if (!last) return "";
  return last.content
    .filter((part): part is { type: "text"; text: string } => part.type === "text")
    .map((part) => part.text)
    .join("\n")
    .trim();
}

function describeError(error: { type: string; message: string; status?: unknown }): string {
  const status = typeof error.status === "number" ? ` (HTTP ${error.status})` : "";
  return `${error.type}${status}${error.message ? `: ${error.message}` : ""}`;
}

export function lastIdleError(messages: SessionMessageInfo[]): string | null {
  const idle = messages.filter((message): message is SessionMessageIdle => message.type === "idle").at(-1);
  return idle?.error ? describeError(idle.error) : null;
}

/** `time.busy` stays set after a session goes idle: it is busy only while `busy` is newer than `idle`. */
export function isBusy(info: Pick<SessionInfo, "time">): boolean {
  const busy = info.time?.busy;
  if (typeof busy !== "number") return false;
  const idle = info.time?.idle;
  return typeof idle !== "number" || idle < busy;
}

function isoOf(ms: unknown): string | undefined {
  return typeof ms === "number" && Number.isFinite(ms) && ms > 0 ? new Date(ms).toISOString() : undefined;
}

const count = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);

export function sessionCost(info: SessionInfo): SessionCost {
  const costUSD = Number.isFinite(info.cost) && info.cost > 0 ? info.cost : 0;
  const tokens = info.tokens;
  const used =
    (tokens?.input ?? 0) + (tokens?.output ?? 0) + (tokens?.reasoning ?? 0) + (tokens?.cache?.read ?? 0) + (tokens?.cache?.write ?? 0);
  const busy = isBusy(info);
  const startedAt = isoOf(info.time?.created);
  const endedAt = busy ? undefined : isoOf(info.time?.idle);
  return {
    id: info.id,
    agent: info.agent ?? null,
    parent: info.parentID ?? null,
    model: info.model ? `${info.model.providerID}/${info.model.id}` : null,
    ...(info.model?.variant ? { variant: info.model.variant } : {}),
    ...(startedAt ? { startedAt } : {}),
    ...(endedAt ? { endedAt } : {}),
    costUSD,
    tokens: {
      input: count(tokens?.input),
      output: count(tokens?.output),
      reasoning: count(tokens?.reasoning),
      cacheRead: count(tokens?.cache?.read),
      cacheWrite: count(tokens?.cache?.write),
    },
    unpriced: costUSD === 0 && used > 0,
    state: busy ? "active" : info.outcome ? "done" : "idle",
  };
}

const MAX_TREE_DEPTH = 8;
const MAX_TREE_PAGES = 20;
const MAX_TREE_SESSIONS = 200;

export async function runCost(client: OpenCodeClient, root: SessionInfo, now: () => number = Date.now): Promise<RunCost> {
  const sessions: SessionCost[] = [sessionCost(root)];
  const infos: SessionInfo[] = [root];
  const seen = new Set<string>([root.id]);
  const marks: string[] = [];
  const updated: Record<string, number> = {};
  const noteUpdated = (info: SessionInfo): void => {
    const at = info.time?.updated;
    if (typeof at === "number" && Number.isFinite(at)) updated[info.id] = at;
  };
  noteUpdated(root);

  const walk = async (parentID: string, depth: number): Promise<void> => {
    if (depth >= MAX_TREE_DEPTH) return;
    let cursor: string | undefined;
    for (let page = 0; page < MAX_TREE_PAGES; page += 1) {
      const listed = await client.session.list({ parentID, order: "asc", ...(cursor ? { cursor } : {}) });
      for (const child of listed.data) {
        if (seen.has(child.id) || sessions.length >= MAX_TREE_SESSIONS) continue;
        seen.add(child.id);
        sessions.push(sessionCost(child));
        infos.push(child);
        noteUpdated(child);
        marks.push(`${child.id}:${child.outcome ?? ""}:${child.time?.idle ?? 0}`);
        await walk(child.id, depth + 1);
      }
      cursor = listed.cursor?.next ?? undefined;
      if (!cursor) return;
    }
  };
  await walk(root.id, 0);

  return {
    totalUSD: sessions.reduce((sum, entry) => sum + entry.costUSD, 0),
    sessions,
    unpriced: sessions.some((entry) => entry.unpriced),
    signature: marks.sort().join(","),
    updated,
    activity: await treeActivity(client, infos.map((info) => ({ info, busy: isBusy(info) })), now()),
  };
}
