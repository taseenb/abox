import { api, ApiFailure } from "./api";

/**
 * The UI's half of an extension page's protocol (`web/public/kit/abox.js` is the page's). The page runs in a frame
 * sandboxed into an opaque origin: no cookie, no login secret, no fetch. It asks here, by `postMessage`, and the broker
 * answers only its own frame (the message's `source`) in its opaque origin (`"null"`), and only for:
 *
 * - `op(name, args)`: a name the page's manifest declares (`web.ops`; the server's summary leaves out any other
 *   extension's operation), through the UI's own op client (session, polling), naming the page (`X-Abox-Page`);
 *   the page never names a hand-off's return path.
 * - `poll(id)`: the operation its route's `?op=` names (a hand-off's callback), and no other.
 * - `handoff(name, args)`: a declared hand-off begin; the broker names this page as the return path and sends the top
 *   window to the box's form page.
 * - `openLink(url)`: an https link with no credentials in it, one at a time; the UI asks the admin in a dialog naming
 *   its host, and on their click opens it in a new tab from its own document (`noopener,noreferrer`). The frame's
 *   sandbox has no `allow-popups`: a page opens nothing itself.
 * - `copy(text)`: one line of plain text (no control character, so a paste never runs itself), 1 to 1000 characters,
 *   while the UI's document holds the admin's click (a click in the frame activates its ancestors); the UI writes it
 *   to the clipboard from its own document. The frame has no `clipboard-write`: a page copies nothing itself.
 *
 * The broker also sends the page the theme (`{abox: "theme"}`), on load and on change.
 */

export interface BrokerPage {
  id: string;
  ops: readonly string[];
}

/** A test replaces it: jsdom has no navigation and no clipboard. */
export const browser = {
  assign: (url: string) => window.location.assign(url),
  open: (url: string) => void window.open(url, "_blank", "noopener,noreferrer"),
  /** The admin's click is still the document's (navigator.userActivation; a browser without it: the clipboard decides). */
  activated: (): boolean => (navigator as { userActivation?: { isActive: boolean } }).userActivation?.isActive ?? true,
  copy: copyToClipboard,
};

/** Writes `text` to the clipboard: the Clipboard API (a secure context), else a hidden field and `copy` (plain http). */
export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard !== undefined) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // refused (no focus, no permission): the older way may still copy
  }
  const field = document.createElement("textarea");
  field.value = text;
  field.readOnly = true;
  field.style.position = "fixed";
  field.style.opacity = "0";
  document.body.append(field);
  field.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
  }
}

/** The longest text a page may copy. */
export const COPY_MAX = 1000;
/** A line break, a control character, a bidirectional override: what may make a pasted line run or read otherwise. */
// eslint-disable-next-line no-control-regex -- the control characters are what it finds
const NOT_PLAIN = /[\u0000-\u001f\u007f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]/;

/** Why the UI copies no page's `value` ("" when it copies it). */
export function copyRefusal(value: unknown): string {
  if (typeof value !== "string" || value === "") return "there is no text to copy";
  if (value.length > COPY_MAX) return `a page copies at most ${COPY_MAX} characters`;
  if (NOT_PLAIN.test(value)) return "a page copies one line of plain text, with no line break or control character";
  return "";
}

export const OP_ID = /^[0-9a-f]{16}$/;
const FLOW_ID = /^[0-9a-f]{16}$/;
/** The catalog's longest timeout (a hand-off's callback seals and probes). */
const POLL_TIMEOUT_S = 660;

/** Asks the admin whether to open `url` (its host named): true on their click. */
export type ConfirmLink = (url: string, host: string) => Promise<boolean>;

export interface BrokerClient {
  op: (name: string, args: object) => Promise<unknown>;
  awaitOp: (id: string, timeoutS: number) => Promise<unknown>;
  assign: (url: string) => void;
  /** Without it, the UI opens no page's link. */
  confirmLink?: ConfirmLink;
  open?: (url: string) => void;
  /** Without them, the UI copies nothing for a page. */
  activated?: () => boolean;
  copy?: (text: string) => Promise<boolean>;
}

/** The UI's op client for page `id`: its requests name the page (`X-Abox-Page`), which the server holds them to. */
export const clientFor = (id: string, confirmLink?: ConfirmLink): BrokerClient => ({
  op: (name, args) => api.op(name, args, { page: id }),
  awaitOp: (id, timeoutS) => api.awaitOp(id, timeoutS),
  assign: (url) => browser.assign(url),
  activated: () => browser.activated(),
  copy: (text) => browser.copy(text),
  ...(confirmLink !== undefined ? { confirmLink, open: (url: string) => browser.open(url) } : {}),
});

/** A page's link the UI may open: https, no user or password in it; else why not. */
export function linkOf(value: unknown): URL | string {
  if (typeof value !== "string" || value.length > 2048) return "the link is not a URL";
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "the link is not a URL";
  }
  if (url.protocol !== "https:") return "a page can open only https links";
  if (url.username !== "" || url.password !== "") return "a page's link cannot contain a user name or password";
  return url;
}

export interface BrokerError {
  kind: string;
  message: string;
  status?: number;
}

export type BrokerReply = { abox: "reply"; id: number; ok: true; result: unknown } | { abox: "reply"; id: number; ok: false; error: BrokerError };

class Refused extends Error {}

const isArgs = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

function errorOf(failure: unknown): BrokerError {
  if (failure instanceof Refused) return { kind: "refused", message: failure.message };
  if (failure instanceof ApiFailure) return { kind: failure.kind, message: failure.message, ...(failure.status !== undefined ? { status: failure.status } : {}) };
  return { kind: "http", message: failure instanceof Error ? failure.message : "the request failed" };
}

/** How long after a declined link the page's next openLink is refused. */
export const LINK_QUIET_MS = 2000;

export function sendTheme(target: Window | null | undefined, theme: "light" | "dark"): void {
  target?.postMessage({ abox: "theme", theme }, "*");
}

/** The listener for the UI's window; `frame` (the page frame's `contentWindow`) is read on every message because a
 * reload replaces it. Anything else is ignored without an answer. */
export function pageBroker(page: BrokerPage, frame: () => Window | null | undefined, returned: string | null, client: BrokerClient = clientFor(page.id)): (event: MessageEvent) => void {
  const declared = new Set(page.ops);
  let asking = false;
  // after the admin's no, the page's next link is refused for a moment: no nag loop of asks
  let quietUntil = 0;
  const allowed = (name: unknown): string => {
    if (typeof name !== "string" || !declared.has(name)) throw new Refused(`this page cannot ask for ${typeof name === "string" ? name : "that"} because its extension does not declare it`);
    return name;
  };
  const argsOf = (value: unknown): Record<string, unknown> => {
    if (value === undefined || value === null) return {};
    if (!isArgs(value)) throw new Refused("the arguments are not an object");
    const args = { ...value };
    delete args.return_path;
    return args;
  };

  async function answer(data: Record<string, unknown>): Promise<unknown> {
    switch (data.call) {
      case "op":
        return client.op(allowed(data.name), argsOf(data.args));
      case "poll": {
        const id = data.op;
        if (typeof id !== "string" || !OP_ID.test(id) || id !== returned) throw new Refused("this page can follow only the operation it returned with");
        return client.awaitOp(id, POLL_TIMEOUT_S);
      }
      case "handoff": {
        const begun = await client.op(allowed(data.name), { ...argsOf(data.args), return_path: `/settings/x/${page.id}` });
        const refused = (begun as { error?: unknown } | null)?.error;
        if (typeof refused === "string") throw new Refused(refused);
        const flow = (begun as { flow?: unknown } | null)?.flow;
        if (typeof flow !== "string" || !FLOW_ID.test(flow)) throw new Refused("the box's answer is not a begun hand-off");
        client.assign(`/handoff/new?flow=${flow}`);
        return begun;
      }
      case "openLink": {
        const url = linkOf(data.url);
        if (typeof url === "string") throw new Refused(url);
        if (client.confirmLink === undefined || client.open === undefined) throw new Refused("this UI does not open links from pages");
        if (asking) throw new Refused("the admin is already being asked about another link");
        if (Date.now() < quietUntil) throw new Refused("the admin has just declined a link. Ask again in a moment");
        asking = true;
        try {
          const yes = await client.confirmLink(url.href, url.host);
          if (yes) client.open(url.href);
          else quietUntil = Date.now() + LINK_QUIET_MS;
          return { opened: yes };
        } finally {
          asking = false;
        }
      }
      case "copy": {
        const why = copyRefusal(data.text);
        if (why !== "") throw new Refused(why);
        if (client.copy === undefined || client.activated === undefined) throw new Refused("this UI does not copy for pages");
        if (!client.activated()) throw new Refused("a page copies only on the admin's click");
        return { copied: await client.copy(data.text as string) };
      }
      default:
        throw new Refused("no such call");
    }
  }

  return (event: MessageEvent) => {
    const target = frame();
    if (target === null || target === undefined || event.source !== target || event.origin !== "null") return;
    const data: unknown = event.data;
    if (!isArgs(data) || data.abox !== "call" || typeof data.id !== "number" || !Number.isSafeInteger(data.id)) return;
    const id = data.id;
    // `"*"` is forced by the opaque origin: a frame that now holds another window (a reload, a navigation) gets nothing
    const reply = (body: BrokerReply) => {
      if (frame() === target) target.postMessage(body, "*");
    };
    answer(data).then(
      (result) => reply({ abox: "reply", id, ok: true, result: result ?? null }),
      (failure: unknown) => reply({ abox: "reply", id, ok: false, error: errorOf(failure) }),
    );
  };
}
