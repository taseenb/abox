/** The installed extensions' runtime summary, `/etc/abox/extensions.json` (world-readable, never a secret). */
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";

import { extensionsPath, summaryOf } from "./notices.js";
import type { PageView } from "./observe/types.js";
import { OPS, type OpSpec } from "./web/ops.js";

/** An extension's id (`ext.IsID`): the page's folder and its route, `/x/<id>/`. */
const EXTENSION_ID = /^[a-z][a-z0-9-]{1,31}$/;

/** The extensions' `repo.prepare` commands, in the order of their ids; skips an entry that is not a command. */
export function prepareCommands(path: string = extensionsPath()): string[] {
  const extensions = summaryOf<{ prepare?: unknown }>(path);
  const commands: string[] = [];
  for (const id of Object.keys(extensions).sort()) {
    const prepare = extensions[id]?.prepare;
    if (!Array.isArray(prepare)) continue;
    for (const command of prepare) {
      if (typeof command === "string" && command.trim() !== "") commands.push(command);
    }
  }
  return commands;
}

/** The extensions' web pages in id order; skips one with no title, a bad id, or ops that are not names. */
export function pagesOf(path: string = extensionsPath()): PageView[] {
  const extensions = summaryOf<{ page?: { title?: unknown; ops?: unknown; harness?: unknown; own_harness?: unknown; subscription?: unknown } }>(path);
  const pages: PageView[] = [];
  for (const id of Object.keys(extensions).sort()) {
    const page = extensions[id]?.page;
    if (!EXTENSION_ID.test(id) || typeof page?.title !== "string" || !Array.isArray(page.ops) || !page.ops.every((op) => typeof op === "string")) continue;
    const rights: PageRights = {
      ...(page.harness === true ? { harness: true } : {}),
      ...(page.own_harness === true ? { own_harness: true } : {}),
      ...(typeof page.subscription === "string" && PROVIDER_ID.test(page.subscription) ? { subscription: page.subscription } : {}),
    };
    pages.push({ id, title: page.title, ops: (page.ops as string[]).filter((op) => pageMayAsk(id, op, rights)), ...rights });
  }
  return pages;
}

/** The core catalog's namespaces (each operation's name before its dot): no extension's id is one (`ext/ops.go`). */
const CORE_NAMESPACES: ReadonlySet<string> = new Set(Object.keys(OPS).map((name) => name.split(".")[0] ?? name));

/** An extension's operation's name, `ID.NAME` (`ext.SplitOpName`). */
const EXT_OP = /^([a-z][a-z0-9-]{1,31})\.([a-z][a-z0-9_]{0,31})$/;

/** A provider's id (`ext` providerIDPattern). */
const PROVIDER_ID = /^[a-z0-9][a-z0-9.-]{0,63}$/;

/**
 * What a page may ask beside its own ops: the box's harness's admin tree (`harness`), its own harness's sign-in
 * (`own_harness`, any release harness's page), its harness's subscription provider's key (`subscription`).
 */
interface PageRights {
  harness?: boolean;
  own_harness?: boolean;
  subscription?: string;
}

/**
 * `op` is a core write a page may not ask: a harness's page may still write the harness admin tree, and ask a
 * `subscription` write (provider.login) for its own subscription provider (the server holds the request's id to it).
 */
export function coreWrite(op: string, rights: PageRights = {}): boolean {
  const spec = Object.hasOwn(OPS, op) ? OPS[op] : undefined;
  return spec?.write === true && !(rights.harness === true && spec.harness === true) && !(rights.subscription !== undefined && spec.subscription === true);
}

/**
 * Page `id` may ask its own extension's ops or a core read (a harness's page: its admin tree's writes, its own
 * subscription provider's key and its own harness's reads by id too); never another extension's, never another core
 * write, never an op abox's own web UI only asks (`no_page`: `abox.ask_stream`), never a harness's own read (`own_harness`:
 * `harness.signin`) from a page that is not a harness's. The engine refuses such a page too; this is the web server's
 * own check.
 */
export function pageMayAsk(id: string, op: string, rights: PageRights = {}): boolean {
  const ns = op.split(".")[0] ?? "";
  if (ns === id) return true;
  const spec = Object.hasOwn(OPS, op) ? OPS[op] : undefined;
  return CORE_NAMESPACES.has(ns) && !coreWrite(op, rights) && spec?.no_page !== true && !(spec?.own_harness === true && rights.own_harness !== true);
}

/**
 * Why a page's `subscription` write (`op` with `args`) is refused: it names a provider (`args.id`) other than the page's
 * own subscription provider; null when it may, or when `op` is no such write.
 */
export function subscriptionRefusal(page: PageView | undefined, op: string, args: unknown): string | null {
  const spec = Object.hasOwn(OPS, op) ? OPS[op] : undefined;
  if (spec?.subscription !== true) return null;
  const id = typeof args === "object" && args !== null && !Array.isArray(args) ? (args as { id?: unknown }).id : undefined;
  if (page?.subscription !== undefined && id === page.subscription) return null;
  return `a harness's page seals only its own provider's key${page?.subscription !== undefined ? ` (${page.subscription})` : ""}`;
}

/**
 * Why a page's `own_harness` read (`op` with `args`, `harness.signin`) is refused: the page is not a harness's, or it
 * names a harness (`args.id`) other than its own; null when it may, or when `op` is no such read (the
 * answer holds the harness's account).
 */
export function ownHarnessRefusal(page: PageView | undefined, op: string, args: unknown): string | null {
  const spec = Object.hasOwn(OPS, op) ? OPS[op] : undefined;
  if (spec?.own_harness !== true) return null;
  const id = typeof args === "object" && args !== null && !Array.isArray(args) ? (args as { id?: unknown }).id : undefined;
  if (page?.own_harness === true && id === page.id) return null;
  return "Only a harness's own page can read its sign-in.";
}

/** `/etc/abox/ext-ops.json`, beside the summary: the installed extensions' operations (the engine writes it). */
export function extOpsPath(): string {
  if (process.env.ABOX_EXT_OPS) return process.env.ABOX_EXT_OPS;
  return join(dirname(extensionsPath()), "ext-ops.json");
}

/**
 * The extensions' operations as allow-list rows, read each request (no restart on apply). A row with a bad name, an ID
 * in a core namespace, or bad fields is skipped.
 */
export function extOpsOf(path: string): Record<string, OpSpec> {
  let rows: unknown;
  try {
    rows = JSON.parse(readFileSync(path, "utf8"));
  } catch {
    return {};
  }
  if (typeof rows !== "object" || rows === null || Array.isArray(rows)) return {};
  const out: Record<string, OpSpec> = {};
  for (const [name, row] of Object.entries(rows as Record<string, unknown>)) {
    const m = EXT_OP.exec(name);
    if (m === null || CORE_NAMESPACES.has(m[1] ?? "") || typeof row !== "object" || row === null) continue;
    const r = row as Record<string, unknown>;
    if (typeof r.write !== "boolean" || typeof r.sensitive !== "boolean" || typeof r.timeout_s !== "number") continue;
    const spec: { -readonly [K in keyof OpSpec]: OpSpec[K] } = { write: r.write, sensitive: r.sensitive, timeout_s: r.timeout_s };
    if (r.callback === true) spec.callback = true;
    if (typeof r.handoff === "string") {
      const h = EXT_OP.exec(r.handoff);
      // a hand-off's callback is the same extension's
      if (h === null || h[1] !== m[1]) continue;
      spec.handoff = r.handoff;
    }
    out[name] = spec;
  }
  return out;
}
