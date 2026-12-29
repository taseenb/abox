import { createContext, useContext } from "react";

import { openPathOf } from "./open-to";

/**
 * The login link's fragment names the boxes (`#grant=TOKEN&box=NAME&boxes=NAME:PORT,…&switch=PORT/TOKEN&to=PATH`);
 * `switch` is the foreground `abox web` service, `to` the page `abox web --open` opens after the login (open-to.ts).
 * When the client has checked the boxes, `seen` is when (Unix seconds), `off` those that did not answer, `unsure` those
 * it cannot tell without a login, `kept` those whose data the computer keeps, listed or not. The fragment never reaches
 * a server; it is kept in `sessionStorage` (per box).
 */

export interface BoxPort {
  name: string;
  port: number;
}

export interface SwitchService {
  port: number;
  token: string;
}

export interface BoxContext {
  box: string | null;
  boxes: BoxPort[];
  switch: SwitchService | null;
  seen?: number;
  off?: string[];
  unsure?: string[];
  kept?: string[];
}

export interface LoginFragment {
  grant: string | null;
  context: BoxContext | null;
  /** The page to open after the login: absent when the link names none, or one the page does not open. */
  to?: string;
}

const NAME = /^[a-z][a-z0-9-]{0,31}$/;
const TOKEN = /^[A-Za-z0-9_-]{20,200}$/;
const NAMES = ["off", "unsure", "kept"] as const;
const KEYS = new Set<string>(["grant", "box", "boxes", "switch", "to", "seen", ...NAMES]);
const MAX_BOXES = 64;
const SEEN = /^[1-9][0-9]{0,11}$/;

const portOf = (text: string): number | null => (/^[1-9][0-9]{0,4}$/.test(text) && Number(text) <= 65535 ? Number(text) : null);

function parseBoxes(text: string): BoxPort[] | null {
  const boxes: BoxPort[] = [];
  for (const entry of text.split(",")) {
    const [name = "", port = "", ...rest] = entry.split(":");
    const number = portOf(port);
    if (rest.length > 0 || !NAME.test(name) || number === null || boxes.some((box) => box.name === name)) return null;
    boxes.push({ name, port: number });
  }
  return boxes.length > MAX_BOXES ? null : boxes;
}

function parseSwitch(text: string): SwitchService | null {
  const [port = "", token = "", ...rest] = text.split("/");
  const number = portOf(port);
  return rest.length === 0 && number !== null && TOKEN.test(token) ? { port: number, token } : null;
}

type Checked = Pick<BoxContext, "seen" | (typeof NAMES)[number]>;

/** What the client found out about the boxes, each part as text; null when one is malformed or none says when. */
function parseChecked(read: (key: string) => string | undefined): Checked | null {
  const seen = read("seen");
  const checked: Checked = {};
  if (seen !== undefined) {
    if (!SEEN.test(seen)) return null;
    checked.seen = Number(seen);
  }
  for (const key of NAMES) {
    const text = read(key);
    if (text === undefined) continue;
    const names = text.split(",");
    if (seen === undefined || names.length > MAX_BOXES || new Set(names).size !== names.length || !names.every((name) => NAME.test(name))) return null;
    checked[key] = names;
  }
  return checked;
}

const MALFORMED: LoginFragment = { grant: "", context: null };

/**
 * Accepted only whole: an unknown or repeated key, or a malformed value, makes it one that cannot log in. A `to` that is
 * not one of the pages `abox web --open` takes is dropped, and the login still works.
 */
export function parseFragment(hash: string): LoginFragment | null {
  if (!hash.startsWith("#grant=") && !hash.startsWith("#box=")) return null;
  const fields = new Map<string, string>();
  for (const part of hash.slice(1).split("&")) {
    const at = part.indexOf("=");
    const key = at > 0 ? part.slice(0, at) : part;
    if (at <= 0 || !KEYS.has(key) || fields.has(key)) return MALFORMED;
    fields.set(key, part.slice(at + 1));
  }
  const rawGrant = fields.get("grant");
  if (rawGrant !== undefined && !TOKEN.test(rawGrant)) return MALFORMED;
  const grant = rawGrant ?? null;
  const to = fields.has("to") ? openPathOf(fields.get("to") ?? "") : null;
  const opens = to !== null ? { to } : {};
  if ([...fields.keys()].every((key) => key === "grant" || key === "to")) return { grant, context: null, ...opens };
  const box = fields.get("box");
  const boxes = fields.has("boxes") ? parseBoxes(fields.get("boxes") ?? "") : [];
  const service = fields.has("switch") ? parseSwitch(fields.get("switch") ?? "") : null;
  const checked = parseChecked((key) => fields.get(key));
  if ((box !== undefined && !NAME.test(box)) || boxes === null || checked === null || (fields.has("switch") && service === null)) return MALFORMED;
  return { grant, context: { box: box ?? null, boxes, switch: service, ...checked }, ...opens };
}

const STORAGE_KEY = "abox-web-box";
export const NO_BOX: BoxContext = { box: null, boxes: [], switch: null };

export function saveBoxContext(context: BoxContext): void {
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(context));
  } catch {
    // storage refused (a private window): the page works without it
  }
}

export function readBoxContext(): BoxContext {
  try {
    const raw = JSON.parse(window.sessionStorage.getItem(STORAGE_KEY) ?? "null") as Partial<BoxContext> | null;
    if (raw === null || typeof raw !== "object") return NO_BOX;
    const box = typeof raw.box === "string" && NAME.test(raw.box) ? raw.box : null;
    const listed = Array.isArray(raw.boxes) && raw.boxes.length > 0 ? raw.boxes.map((b) => `${String(b.name)}:${String(b.port)}`).join(",") : null;
    const boxes = listed === null ? [] : (parseBoxes(listed) ?? []);
    const service = raw.switch ? parseSwitch(`${String(raw.switch.port)}/${String(raw.switch.token)}`) : null;
    const checked = parseChecked((key) => (raw[key as keyof BoxContext] === undefined ? undefined : String(raw[key as keyof BoxContext])));
    return { box, boxes, switch: service, ...checked };
  } catch {
    return NO_BOX;
  }
}

/**
 * Built with `URL` so the bundle names the loopback as a plain literal: tests/web-dist.test.sh refuses a build that names
 * any other origin, and reads `http://127.0.0.1:${…}` as one.
 */
export function switchUrl(service: SwitchService, kind: "switch" | "fresh", box: string): string {
  const url = new URL("http://127.0.0.1/");
  url.port = String(service.port);
  url.pathname = `/${kind}/${service.token}/${encodeURIComponent(box)}`;
  return url.href;
}

/** The same service's pages for Configuration › Boxes: it checks the boxes again, or asks before it changes the list. */
export function manageUrl(service: SwitchService, kind: "boxes" | "remove" | "purge", from: string, box?: string): string {
  const url = new URL(switchUrl(service, "switch", from));
  url.pathname = `/${kind}/${service.token}/${encodeURIComponent(from)}${box === undefined ? "" : `/${encodeURIComponent(box)}`}`;
  return url.href;
}

/** Whether a box answered the client: `unknown` where nobody checked, or where it cannot tell without a login. */
export type BoxState = "on" | "off" | "unknown";

export function boxState(context: BoxContext, name: string): BoxState {
  if (name === context.box) return "on";
  if (context.off?.includes(name)) return "off";
  return context.seen === undefined || context.unsure?.includes(name) ? "unknown" : "on";
}

const ORDER: Record<BoxState, number> = { on: 0, unknown: 1, off: 2 };
/** The boxes as a person looks for them: this one, those that answer, then those that do not; by name in each. */
export function boxesInOrder(context: BoxContext): { name: string; state: BoxState; current: boolean }[] {
  return context.boxes
    .map(({ name }) => ({ name, state: boxState(context, name), current: name === context.box }))
    .sort((a, b) => Number(b.current) - Number(a.current) || ORDER[a.state] - ORDER[b.state] || a.name.localeCompare(b.name));
}

export interface BoxInfo extends BoxContext {
  name: string | null;
}

export const BoxInfoContext = createContext<BoxInfo>({ ...NO_BOX, name: null });

export const useBox = (): BoxInfo => useContext(BoxInfoContext);
