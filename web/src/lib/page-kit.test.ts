import { readFileSync } from "node:fs";
import { join } from "node:path";
import { runInNewContext } from "node:vm";
import { describe, expect, it, vi } from "vitest";

const SOURCE = readFileSync(join(import.meta.dirname, "..", "..", "public", "kit", "abox.js"), "utf8");
const ORIGIN = "http://127.0.0.1:49381";

interface Kit {
  op(name: string, args?: object): Promise<unknown>;
  poll(id: string): Promise<unknown>;
  handoff(name: string, args?: object): Promise<unknown>;
  openLink(url: string): Promise<unknown>;
  returned: string | null;
  theme(): string;
  onTheme(listener: (theme: string) => void): void;
  /** abox.ui (web/kit/abox.d.ts, AboxUI) */
  ui: Record<"el" | "icon" | "status" | "row" | "section" | "button" | "failed", (...args: unknown[]) => HTMLElement>;
}

function load({ framed = true, search = "" } = {}) {
  const posted: { message: Record<string, unknown>; target: string }[] = [];
  const classes = new Set<string>();
  let listener: (event: { source: unknown; origin: string; data: unknown }) => void = () => undefined;
  const parent = { postMessage: (message: Record<string, unknown>, target: string) => posted.push({ message, target }) };
  const window: Record<string, unknown> = {
    addEventListener: (_type: string, fn: typeof listener) => {
      listener = fn;
    },
    matchMedia: () => ({ matches: false }),
  };
  window.parent = framed ? parent : window;
  // the page's document: its root's classes, and jsdom's elements for abox.ui
  const document = {
    documentElement: { classList: { toggle: (name: string, on: boolean) => (on ? classes.add(name) : classes.delete(name)) } },
    createElement: (tag: string) => globalThis.document.createElement(tag),
  };
  runInNewContext(SOURCE, { window, document, location: { origin: ORIGIN, search }, URLSearchParams, Map, Promise, Object, Error });
  const kit = window.abox as Kit;
  const send = (data: unknown, source: unknown = parent, origin = ORIGIN) => listener({ source, origin, data });
  return { kit, posted, classes, send };
}

describe("the page kit", () => {
  it("asks its parent, in the UI's origin, and resolves with the broker's reply", async () => {
    const { kit, posted, send } = load();
    const asked = kit.op("auth.status", { id: "github" });
    expect(posted).toEqual([{ message: { abox: "call", id: 1, call: "op", name: "auth.status", args: { id: "github" } }, target: ORIGIN }]);
    send({ abox: "reply", id: 1, ok: true, result: { mode: "token" } });
    await expect(asked).resolves.toEqual({ mode: "token" });
  });

  it("asks its parent to open a link: the UI decides", async () => {
    const { kit, posted, send } = load();
    const opened = kit.openLink("https://github.com/apps/x/installations/new");
    expect(posted).toEqual([{ message: { abox: "call", id: 1, call: "openLink", url: "https://github.com/apps/x/installations/new" }, target: ORIGIN }]);
    send({ abox: "reply", id: 1, ok: true, result: { opened: true } });
    await expect(opened).resolves.toEqual({ opened: true });
  });

  it("rejects with the broker's error kind, and ignores a reply from another window or origin", async () => {
    const { kit, send } = load();
    const asked = kit.op("config.read");
    send({ abox: "reply", id: 1, ok: true, result: "forged" }, {});
    send({ abox: "reply", id: 1, ok: true, result: "forged" }, undefined, "http://evil.example");
    send({ abox: "reply", id: 1, ok: false, error: { kind: "refused", message: "this page may not ask config.read" } });
    await expect(asked).rejects.toMatchObject({ name: "AboxError", kind: "refused", message: "this page may not ask config.read" });
  });

  it("follows the UI's theme, and reads the operation it came back with", () => {
    const { kit, classes, send } = load({ search: "?op=0123456789abcdef" });
    expect(kit.theme()).toBe("light");
    const seen = vi.fn();
    kit.onTheme(seen);
    send({ abox: "theme", theme: "dark" });
    expect(kit.theme()).toBe("dark");
    expect([...classes]).toEqual(["dark"]);
    expect(seen).toHaveBeenCalledWith("dark");
    expect(kit.returned).toBe("0123456789abcdef");
    expect(load({ search: "?op=../../api" }).kit.returned).toBeNull();
  });

  it("asks nothing when it is not framed", async () => {
    const { kit, posted } = load({ framed: false });
    await expect(kit.op("auth.status")).rejects.toMatchObject({ kind: "unframed" });
    expect(posted).toEqual([]);
  });

  it("builds the pages' markup on the kit's classes, and keeps abox.ui frozen", () => {
    const { kit } = load();
    const { el, icon, status, row, section, button, failed } = kit.ui;
    expect(Object.isFrozen(kit.ui)).toBe(true);
    expect(el("p", { className: "muted", textContent: "the " }, null, el("code", { textContent: "box" }), undefined, ".").outerHTML).toBe(
      '<p class="muted">the <code>box</code>.</p>',
    );
    expect(icon("extension").outerHTML).toBe('<span class="icon" data-icon="extension"></span>');
    expect(status("active", "ok").outerHTML).toBe('<span class="status ok"><span class="icon" data-icon="ok"></span>active</span>');
    expect(status("unknown").outerHTML).toBe('<span class="status"><span class="icon" data-icon="neutral"></span>unknown</span>');
    expect(row("API", status("answers", "ok"), "9998", null).outerHTML).toBe(
      '<li class="row"><div class="main"><div class="title">API</div></div>' +
        '<span class="status ok"><span class="icon" data-icon="ok"></span>answers</span><span class="value">9998</span></li>',
    );
    expect(row(el("div", { className: "meta", textContent: "a note" })).outerHTML).toBe('<li class="row"><div class="main"><div class="meta">a note</div></div></li>');
    expect(failed("Could not ask the box").outerHTML).toBe('<p class="alert error">Could not ask the box</p>');
    const clicked = vi.fn();
    const go = button("Refresh", clicked);
    go.click();
    expect(clicked).toHaveBeenCalledTimes(1);
    expect(go.outerHTML).toBe('<button type="button" class="xs">Refresh</button>');
    expect(button("Save", clicked, "sm primary").className).toBe("sm primary");
    expect(section("memory", "extension", "Memory", ["Memory ", el("code", { textContent: "2.3.0" })], [go], failed("down"), null).outerHTML).toBe(
      '<section class="section" aria-labelledby="memory"><div class="section-header"><div><span class="icon" data-icon="extension"></span>' +
        '<div><h2 id="memory">Memory</h2><p>Memory <code>2.3.0</code></p></div></div>' +
        '<div class="actions"><button type="button" class="xs">Refresh</button></div></div><p class="alert error">down</p></section>',
    );
    expect(section("bare", "file", "Bare", [], []).outerHTML).toBe(
      '<section class="section" aria-labelledby="bare"><div class="section-header"><div><span class="icon" data-icon="file"></span>' +
        '<div><h2 id="bare">Bare</h2></div></div></div></section>',
    );
  });
});
