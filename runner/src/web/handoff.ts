/**
 * The browser hand-off: a begin op answers a form to post to another site and a state; the server keeps them in memory
 * and gives the browser only the flow's id. The form page's CSP lets it post to that site alone. The site returns to
 * `/api/handoff/callback?code&state` with no session (a cross-site navigation never brings a `SameSite=Strict` cookie):
 * the state is matched here (constant time, once) and the callback op runs as the session that began the flow.
 *
 * One flow at a time: a new begin replaces it. Nothing of a flow (state, code) is logged.
 */
import { randomBytes, timingSafeEqual } from "node:crypto";

/**
 * A begin op's answer: `post_url`, its fields (`manifest` for the core's App flow, `fields` for an extension op's),
 * `state`, `expires_at`, and an extension op's `keep` (for the callback, never the browser).
 */
interface Begun {
  post_url: string;
  manifest?: string;
  fields?: Record<string, string>;
  keep?: unknown;
  state: string;
  expires_at: string;
  [view: string]: unknown;
}

/** An extension op's `keep`, at most (`ext.OpKeepMax`). */
const KEEP_MAX_BYTES = 4096;
const FIELD_NAME = /^[A-Za-z_][A-Za-z0-9_.-]{0,63}$/;

interface Handoff {
  id: string;
  state: string;
  postUrl: string;
  fields: Record<string, string>;
  /** An extension op's keep (the callback gets `{code, kept}`, never the state); undefined for the core's flow. */
  kept?: unknown;
  account: string;
  owner: string;
  loginAt: number;
  expires: number;
  callbacks: number[];
  callback: string;
  returnPath: string;
}

const FLOW_MS = 15 * 60_000;
/**
 * Callbacks a minute: five for the pending flow's state, five for anything else together, so answers that are not the
 * other site's never use up the flow's own.
 */
export const CALLBACK_RATE = 5;

const STATE = /^[0-9a-f]{64}$/;
const CODE = /^[A-Za-z0-9_-]{1,200}$/;
export const FLOW_ID = /^[0-9a-f]{16}$/;
/** Where a hand-off may return: an extension's page in Settings, nowhere else (no open redirect). */
export const RETURN_PATH = /^\/settings\/x\/[a-z][a-z0-9-]{1,31}$/;

function isBegun(value: unknown): value is Begun {
  if (typeof value !== "object" || value === null) return false;
  const b = value as Record<string, unknown>;
  const fields =
    typeof b.manifest === "string"
      ? b.fields === undefined && b.keep === undefined
      : typeof b.fields === "object" &&
        b.fields !== null &&
        !Array.isArray(b.fields) &&
        Object.entries(b.fields).every(([k, v]) => FIELD_NAME.test(k) && typeof v === "string");
  const keep = b.keep === undefined || (typeof b.keep === "object" && b.keep !== null && !Array.isArray(b.keep) && JSON.stringify(b.keep).length <= KEEP_MAX_BYTES);
  return (
    typeof b.post_url === "string" &&
    /^https?:\/\//.test(b.post_url) &&
    fields &&
    keep &&
    typeof b.state === "string" &&
    STATE.test(b.state) &&
    // abox's state is in the form's action, and only abox's
    new URL(b.post_url).searchParams.getAll("state").every((v) => v === b.state) &&
    typeof b.expires_at === "string"
  );
}

export class Handoffs {
  private flow: Handoff | null = null;
  private callbacks: number[] = [];
  private readonly now: () => number;

  constructor(now?: () => number) {
    this.now = now ?? Date.now;
  }

  keep(result: unknown, owner: string, loginAt: number, callback: string, returnPath: string): Record<string, unknown> | null {
    if (!isBegun(result)) return null;
    const { post_url, manifest, fields, keep, state, expires_at, ...view } = result;
    const at = this.now();
    const stated = Date.parse(expires_at);
    const expires = Number.isNaN(stated) ? at + FLOW_MS : Math.min(stated, at + FLOW_MS);
    const id = randomBytes(8).toString("hex");
    this.flow = {
      id,
      state,
      postUrl: post_url,
      fields: manifest !== undefined ? { manifest } : { ...(fields ?? {}) },
      ...(manifest === undefined ? { kept: keep ?? {} } : {}),
      account: typeof view.account === "string" ? view.account : "",
      owner,
      loginAt,
      expires,
      callbacks: [],
      callback,
      returnPath,
    };
    return { ...view, flow: id, expires_at: new Date(expires).toISOString() };
  }

  private live(): Handoff | null {
    if (this.flow !== null && this.now() >= this.flow.expires) this.flow = null;
    return this.flow;
  }

  forSession(id: string, owner: string): Handoff | null {
    const flow = this.live();
    return flow !== null && flow.id === id && flow.owner === owner ? flow : null;
  }

  allowCallback(state: string | null): boolean {
    const at = this.now();
    const flow = this.live();
    const mine = flow !== null && state !== null && STATE.test(state) && timingSafeEqual(Buffer.from(state), Buffer.from(flow.state));
    const recent = (mine ? flow.callbacks : this.callbacks).filter((t) => at - t < 60_000);
    const allowed = recent.length < CALLBACK_RATE;
    if (allowed) recent.push(at);
    if (mine) flow.callbacks = recent;
    else this.callbacks = recent;
    return allowed;
  }

  take(state: string): Handoff | null {
    const flow = this.live();
    if (flow === null || !STATE.test(state)) return null;
    if (!timingSafeEqual(Buffer.from(state), Buffer.from(flow.state))) return null;
    this.flow = null;
    return flow;
  }
}

export function callbackShapes(code: string | null, state: string | null): { code: string; state: string } | null {
  return code !== null && state !== null && CODE.test(code) && STATE.test(state) ? { code, state } : null;
}

/** The callback op's arguments: an extension flow gets `{code, kept}`, never the state; the core's flow `{code, state}`. */
export function callbackArgs(flow: Handoff, params: { code: string; state: string }): Record<string, unknown> {
  return flow.kept === undefined ? params : { code: params.code, kept: flow.kept };
}

const escapeHtml = (text: string): string =>
  text.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c] ?? c);

export const FLOW_SCRIPT = `"use strict";
(function () {
  var form = document.getElementById("manifest-form");
  if (form) {
    form.submit();
    return;
  }
  var next = document.body.getAttribute("data-next");
  if (next && next.charAt(0) === "/" && next.charAt(1) !== "/") location.replace(next);
})();
`;

export function formCsp(postUrl: string): string {
  return `default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; form-action ${new URL(postUrl).origin}; frame-ancestors 'none'; base-uri 'none'`;
}

const STYLE = "font-family: system-ui, sans-serif; max-width: 36rem; margin: 3rem auto; padding: 0 1rem; line-height: 1.5";

function page(title: string, body: string, attrs = ""): string {
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${escapeHtml(title)}</title></head><body style="${STYLE}"${attrs}>${body}<script src="/handoff/flow.js"></script></body></html>`;
}

export function formPage(flow: Handoff): string {
  const site = new URL(flow.postUrl).host;
  const who = flow.account === "" ? "" : ` Sign in there as <strong>${escapeHtml(flow.account)}</strong> (or a member of it who may act for it).`;
  return page(
    `abox: continue to ${site}`,
    `<p>Sending the box's request to ${escapeHtml(site)}…${who} Then confirm it there.</p>` +
      `<form id="manifest-form" method="post" action="${escapeHtml(flow.postUrl)}">${Object.entries(flow.fields)
        .map(([name, value]) => `<input type="hidden" name="${escapeHtml(name)}" value="${escapeHtml(value)}">`)
        .join("")}<button type="submit">Continue</button></form>`,
  );
}

export function callbackPage(next: string | null, message: string): string {
  const link = next ?? "/settings";
  return page(
    "abox: back from the hand-off",
    `<p>${escapeHtml(message)}</p><p><a href="${escapeHtml(link)}">Continue to Settings</a></p>`,
    next === null ? "" : ` data-next="${escapeHtml(next)}"`,
  );
}
