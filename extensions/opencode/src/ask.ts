// agent-harness@1's `ask` on OpenCode: a session of the `ask` agent (rendered beside the role agents, every action
// denied, not a role) in an empty private folder, on the ask's own server (askserver.ts: its configuration has
// no instructions, skills, plugins or MCP servers of abox's, the extensions' or the admin's); its first prompt's text
// the ask's instructions, the context and the question (OpenCode's prompt takes no system prompt); polled until its turn
// ends; the answer its last assistant text, the cost the session's; then the session is removed. A server just started
// lists no model until its plugins settle, then its providers' as they load: on a cold server (the ask's, not up before
// this ask: askserver.ts; with none, the shared one, whose start is not known) a list without the model is read again,
// within the ask's bound (MODEL_WAIT_MS at most); a warm server's is refused at once, as on
// Claude. The server is warm once an ask read its list whole (its model listed, or its wait ended), never by a cancelled
// wait. A model it cannot run is refused in words whose subject is the model (the caller names it).
// The folder is one per box (OpenCode keeps a location per folder: a folder per ask would open a new one each time),
// emptied before and after each ask, under the harness's data folder, never a repository's. One at a time (so
// the folder is never shared); interrupted past its bound, or when its request closes (OpenCode's `session.interrupt`,
// then the session removed). The model's failure is `failed`; its provider refusing the box's key or sign-in (the
// turn's structured error, never its words) is `rejected`. OpenCode 2.4 has no output limit of an agent's or a prompt's
// own: the 64 KiB cut is the guard.
// `askStream` (agent-harness@1 revision 2) is the same ask, its text sent as it comes: from the ask server's events
// (events.ts; OpenCode stores a text part only when it ends), else each poll's read of the session's
// messages. The last assistant message's text past what was sent goes as a delta (text that does not extend it waits
// for the end), and at the end the final text's rest (a final text that does not extend it follows it whole, after a
// blank line). A feed that fails, ends or does not connect leaves the polls alone; it is closed at the end. With the
// text as it comes, the box's 64 KiB cut closes the request during the turn, which interrupts it.
import { chmodSync, lstatSync, mkdirSync, readdirSync, rmSync } from "node:fs";
import { join } from "node:path";

import { ASK_TIMEOUT_MS, answerText, askInstructions, askRequest } from "../contracts/agent-harness@1/ask.ts";
import {
  type AskAnswer,
  type AskCall,
  type AskRequest,
  type AskStreamCall,
  type AskStreamEnd,
  HarnessError,
} from "../contracts/agent-harness@1/types.ts";
import { ASK_AGENT } from "./agents.ts";
import type { AskServer } from "./askserver.ts";
import { type EventSource, type Feed, openFeed, textOf } from "./events.ts";
import * as oc from "./opencode.ts";
import type { OpenCodeClient } from "./opencode.ts";
import type { SessionMessageAssistant, SessionMessageIdle, SessionMessageInfo } from "./client.ts";
import { boundText, type ModelRef, modelString, parseModelRef } from "./refs.ts";

const BUSY = "another question is being answered: ask again when it is done";
/** What a cancelled ask throws: its request closed, nobody reads it. */
export const CANCELLED = "the question was cancelled: its request closed";
/** How often a running ask's session is read. */
const POLL_MS = 500;
/** How long an ask on a cold server reads a list without its model again (plugins settling, providers loading), at most. */
const MODEL_WAIT_MS = 30_000;
/** The ask's folder, one per box, under AskSetup.dir. */
export const ASK_FOLDER = "question";

interface AskSetup {
  /** Where the ask's private folder is (server.ts askRoot). */
  dir: string;
  pluginWaitMs: number;
  /** How long an ask waits for its answer (default ASK_TIMEOUT_MS, 120 s), and how often it reads the session. */
  timeoutMs?: number;
  pollMs?: number;
  log: (event: Record<string, unknown>) => void;
  /** The ask's own server (askserver.ts; server.ts starts it): each ask's client, released after it. None: `client`'s. */
  server?: AskServer;
  /** The ask server's events (events.ts `eventFeed`), for the stream's form; none: the polls alone. */
  events?: EventSource;
  /** How long the stream waits for the events to connect (default events.ts CONNECT_MS). */
  connectMs?: number;
}

/** The ask's first prompt: the purpose's instructions, the context, then the question. */
function askPrompt(context: string, question: string, purpose?: AskRequest["purpose"]): string {
  return `${askInstructions(purpose)}\n\n<context>\n${context}\n</context>\n\n${question}`;
}

/** The harness asked and the model failed: `failed` (root's `failed`, not a refusal). */
const failed = (why: string): HarnessError => new HarnessError("failed", why);

/** The turn's error says its provider refused the box's key or sign-in: OpenCode's ProviderAuthError, or HTTP 401/403. */
function signedOut(messages: SessionMessageInfo[]): boolean {
  const error = messages.filter((m): m is SessionMessageIdle => m.type === "idle").at(-1)?.error;
  return error !== undefined && (error.type === "ProviderAuthError" || error.status === 401 || error.status === 403);
}
const message = (error: unknown): string => (error instanceof Error ? error.message : String(error));

/** The ask operations over `client`, `ask` and its stream's form: one question at a time. */
export function askWith(client: OpenCodeClient, setup: AskSetup): {
  ask: (body: AskRequest, call?: AskCall) => Promise<AskAnswer>;
  askStream: (body: AskRequest, call: AskStreamCall) => Promise<AskStreamEnd>;
} {
  let asking = false;
  const asked = async (body: AskRequest, call: AskCall | undefined, delta?: (text: string) => void): Promise<AskAnswer> => {
    const request = askRequest(body);
    let ref: ModelRef;
    try {
      ref = parseModelRef(request.model);
    } catch (error) {
      throw new HarnessError("model_unusable", message(error));
    }
    if (asking) throw new HarnessError("unavailable", BUSY);
    asking = true;
    try {
      if (setup.server === undefined) return await answer(client, setup, request, ref, { cold: true, whole: false }, call?.signal, delta);
      const own = await setup.server.client();
      const list = { cold: own.cold, whole: false };
      try {
        return await answer(own.client, setup, request, ref, list, call?.signal, delta);
      } finally {
        setup.server.release(list.whole);
      }
    } finally {
      asking = false;
    }
  };
  return {
    ask: async (body, call) => {
      const got = await asked(body, call);
      return { ...got, text: answerText(got.text) };
    },
    // the reader trims and cuts the stream (the box at 64 KiB): the text goes as the session holds it
    askStream: async (body, call) => {
      const got = await asked(body, call, (text) => call.delta(text));
      return { model: got.model, costUSD: got.costUSD, unpriced: got.unpriced };
    },
  };
}

/** The last assistant message's text as the session holds it now (its text parts joined by a line break), leading spaces left out. */
export function liveText(messages: SessionMessageInfo[]): string {
  const last = messages.filter((m): m is SessionMessageAssistant => m.type === "assistant").at(-1);
  if (!last) return "";
  return last.content.filter((part): part is { type: "text"; text: string } => part.type === "text").map((part) => part.text).join("\n").trimStart();
}

/** A wait of `ms` that a closed request ends early. */
function pause(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const done = (): void => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    if (signal?.aborted) done();
    else signal?.addEventListener("abort", done, { once: true });
  });
}

/** The server's model list as the ask found it: `cold` (it may wait for its model), `whole` once this ask read it whole. */
interface ListRead {
  cold: boolean;
  whole: boolean;
}

async function answer(client: OpenCodeClient, setup: AskSetup, asked: AskRequest, ref: ModelRef, list: ListRead, signal?: AbortSignal,
  delta?: (text: string) => void): Promise<AskAnswer> {
  const cancelled = (): HarnessError => {
    setup.log({ level: "info", msg: "the ask was cancelled: its request closed" });
    return new HarnessError("unavailable", CANCELLED);
  };
  if (signal?.aborted) throw cancelled();
  const limit = setup.timeoutMs ?? ASK_TIMEOUT_MS;
  const deadline = Date.now() + limit;
  // a cold server lists no model until its plugins settle, then its providers' as they load: read again while the model
  // is not listed (a listed model's missing variant is refused at once); a warm server's list is whole: refused at once
  const listedBy = list.cold ? Math.min(deadline, Date.now() + MODEL_WAIT_MS) : 0;
  let listed = await client.model.list({});
  let problem = oc.listedProblem(listed, ref);
  while (problem !== null && problem.cause !== "variant" && Date.now() < listedBy && !signal?.aborted) {
    await pause(Math.min(setup.pollMs ?? POLL_MS, Math.max(0, listedBy - Date.now())), signal);
    listed = await client.model.list({});
    problem = oc.listedProblem(listed, ref);
  }
  // the list is whole once it lists the model (a missing variant too) or the wait ended; a cancelled wait never says so
  list.whole = problem === null || problem.cause === "variant" || (!signal?.aborted && Date.now() >= listedBy);
  if (signal?.aborted) throw cancelled();
  if (problem) throw new HarnessError("model_unusable", problem.cause === "variant" ? `${ref.providerID}/${ref.id} ${problem.detail}` : problem.detail);
  const folder = askFolder(setup.dir);
  let id: string | null = null;
  let feed: Feed | null = null;
  try {
    id = (await oc.createSession(client, { agent: ASK_AGENT, directory: folder, title: "abox ask", model: ref })).id;
    if (!(await oc.awaitPlugins(client, folder, setup.pluginWaitMs))) {
      setup.log({ level: "warn", msg: `no plugin settled at the ask's location within ${boundText(setup.pluginWaitMs)}: it goes on`, session_id: id });
    }
    if (signal?.aborted) throw cancelled();
    // the stream's form: the text so far, from the events as they come, else read with each poll
    let sent = "";
    const session = id;
    const send = (live: string): void => {
      if (delta === undefined || signal?.aborted || live.length <= sent.length || !live.startsWith(sent)) return;
      delta(live.slice(sent.length));
      sent = live;
    };
    if (delta !== undefined && setup.events !== undefined) {
      const text = textOf(session);
      const opened = openFeed(setup.events, (event) => {
        const live = text.add(event);
        if (live !== null) send(live);
      }, setup.log, setup.connectMs);
      feed = opened;
      if (!(await opened.connected)) {
        opened.close();
        feed = null;
      }
      if (signal?.aborted) throw cancelled(); // a Stop during the connect wait: no prompt, no turn
    }
    const follow = async (): Promise<void> => {
      if (delta === undefined || signal?.aborted || feed?.live() === true) return;
      send(liveText((await oc.messages(client, session)).flatMap((page) => page.messages)));
    };
    const baseline = await oc.baselineIdle(client, id);
    await oc.firstPrompt(client, id, askPrompt(asked.context, asked.question, asked.purpose));
    let info = await oc.getSession(client, id);
    while (!oc.isComplete(info, baseline)) {
      await follow();
      if (signal?.aborted) {
        await oc.interrupt(client, id).catch(() => false);
        throw cancelled();
      }
      if (Date.now() >= deadline) {
        await oc.interrupt(client, id).catch(() => false);
        throw failed(`no answer within ${boundText(limit)}: ask again`);
      }
      await pause(setup.pollMs ?? POLL_MS, signal);
      if (signal?.aborted) continue;
      info = await oc.getSession(client, id);
    }
    // the turn ended: no event's text after the final one
    feed?.close();
    const messages = (await oc.messages(client, id)).flatMap((page) => page.messages);
    if (info.outcome !== "succeeded") {
      const why = oc.lastIdleError(messages) ?? info.outcome ?? "no outcome";
      if (signedOut(messages)) throw new HarnessError("rejected", `the model's provider refused this box's key or sign-in: ${why}`);
      throw failed(`the model did not answer: ${why}`);
    }
    const text = oc.finalText(messages);
    if (text === "") throw failed("the model gave an empty answer: ask again");
    if (delta !== undefined) {
      // the final text's rest; one that does not extend what was sent (another message became the last) follows it
      if (text.startsWith(sent)) {
        if (text.length > sent.length) delta(text.slice(sent.length));
      } else if (!sent.startsWith(text)) delta(`\n\n${text}`);
    }
    const cost = oc.sessionCost(info);
    return { text, model: modelString(ref), costUSD: cost.costUSD, unpriced: cost.unpriced };
  } finally {
    feed?.close();
    const sessionID = id;
    if (sessionID !== null) {
      await client.session.remove({ sessionID }).catch((error: unknown) =>
        setup.log({ level: "warn", msg: "the ask's session was not removed", session_id: sessionID, error: message(error) }));
    }
    emptied(folder);
  }
}

/**
 * The ask's folder under `dir`, private and empty: what is there that is not a folder (a link, a file) is removed, never
 * followed; what the folder holds (nothing an ask leaves, its agent denies every action) is removed.
 */
function askFolder(dir: string): string {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const folder = join(dir, ASK_FOLDER);
  const found = lstatSync(folder, { throwIfNoEntry: false });
  if (found !== undefined && !found.isDirectory()) rmSync(folder, { force: true });
  mkdirSync(folder, { recursive: true, mode: 0o700 });
  chmodSync(folder, 0o700);
  return emptied(folder);
}

function emptied(folder: string): string {
  for (const entry of readdirSync(folder)) rmSync(join(folder, entry), { recursive: true, force: true });
  return folder;
}
