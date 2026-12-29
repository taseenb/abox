import { afterEach, describe, expect, it, vi } from "vitest";

import { fakeApi, json } from "@/test-server";

import { ApiFailure } from "./api";
import { browser, clientFor, COPY_MAX, copyRefusal, copyToClipboard, LINK_QUIET_MS, pageBroker, sendTheme, type BrokerReply } from "./page-broker";

const PAGE = { id: "hello", ops: ["auth.status", "hello.set_key", "hello.begin"] };
const RETURNED = "0123456789abcdef";

/** The page's frame: a window whose answers are kept. */
function frame() {
  const replies: BrokerReply[] = [];
  const win = { postMessage: vi.fn((message: BrokerReply) => replies.push(message)) } as unknown as Window;
  return { win, replies };
}

const event = (data: unknown, source: unknown, origin = "null") => ({ data, source, origin }) as unknown as MessageEvent;

async function settled(replies: BrokerReply[], count = 1) {
  await vi.waitFor(() => expect(replies).toHaveLength(count));
  return replies;
}

const done = (result: unknown) => json(200, { id: "a".repeat(16), ok: true, result });

describe("the page broker", () => {
  afterEach(() => vi.restoreAllMocks());

  it("asks a declared op through the UI's client, and answers the page", async () => {
    const asked: unknown[] = [];
    fakeApi({
      "/api/ops/auth.status": (_url, init) => {
        asked.push(JSON.parse(String(init.body)));
        return done({ credentials: [] });
      },
    });
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null);
    broker(event({ abox: "call", id: 7, call: "op", name: "auth.status", args: { return_path: "/settings/x/other", id: "hello" } }, win));
    await settled(replies);
    expect(replies[0]).toEqual({ abox: "reply", id: 7, ok: true, result: { credentials: [] } });
    // the page never names a hand-off's return path
    expect(asked).toEqual([{ id: "hello" }]);
  });

  it("names the page on every request (the server holds it to the page's own ops), and refuses another extension's op", async () => {
    const pages: (string | undefined)[] = [];
    fakeApi({
      "/api/ops/optest.echo": (_url, init) => {
        pages.push((init.headers as Record<string, string>)["X-Abox-Page"]);
        return done({ said: "hi" });
      },
    });
    const { win, replies } = frame();
    const broker = pageBroker({ id: "optest", ops: ["optest.echo"] }, () => win, null);
    broker(event({ abox: "call", id: 1, call: "op", name: "optest.echo" }, win));
    broker(event({ abox: "call", id: 2, call: "op", name: "other.echo" }, win));
    await settled(replies, 2);
    expect(pages).toEqual(["optest"]);
    expect(replies.find((r) => r.id === 2)).toMatchObject({ ok: false, error: { kind: "refused" } });
  });

  it("refuses an op its extension does not declare, without a request", async () => {
    const asked = fakeApi({});
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null);
    broker(event({ abox: "call", id: 1, call: "op", name: "config.read" }, win));
    await settled(replies);
    expect(replies[0]).toMatchObject({ id: 1, ok: false, error: { kind: "refused" } });
    expect([...asked]).toEqual([]);
  });

  it("ignores a message from another window or from an origin that is not the sandbox's", async () => {
    const asked = fakeApi({ "/api/ops/auth.status": () => done({}) });
    const { win, replies } = frame();
    const other = frame();
    const broker = pageBroker(PAGE, () => win, null);
    const call = { abox: "call", id: 1, call: "op", name: "auth.status" };
    broker(event(call, other.win));
    broker(event(call, win, "http://localhost:3000"));
    broker(event(call, win, window.location.origin));
    broker(event({ ...call, id: "1" }, win));
    broker(event("call", win));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(replies).toEqual([]);
    expect(other.replies).toEqual([]);
    expect([...asked]).toEqual([]);
  });

  it("follows only the operation its route came back with", async () => {
    const asked = fakeApi({ [`/api/ops/${RETURNED}`]: () => json(200, { id: RETURNED, state: "done", status: 200, answer: { id: RETURNED, ok: true, result: { slug: "abox-test" } } }) });
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, RETURNED);
    broker(event({ abox: "call", id: 1, call: "poll", op: "fedcba9876543210" }, win));
    broker(event({ abox: "call", id: 2, call: "poll", op: "../../api/runs" }, win));
    await settled(replies, 2);
    expect(replies.map((r) => r.ok)).toEqual([false, false]);
    expect([...asked]).toEqual([]);
    broker(event({ abox: "call", id: 3, call: "poll", op: RETURNED }, win));
    await settled(replies, 3);
    expect(replies[2]).toEqual({ abox: "reply", id: 3, ok: true, result: { slug: "abox-test" } });
    expect([...asked]).toEqual([`/api/ops/${RETURNED}`]);
  });

  it("begins a hand-off with this page as its return path, then sends the top window to the box's form page", async () => {
    const assign = vi.spyOn(browser, "assign").mockImplementation(() => undefined);
    const bodies: unknown[] = [];
    fakeApi({
      "/api/ops/hello.begin": (_url, init) => {
        bodies.push(JSON.parse(String(init.body)));
        return done({ flow: "fedcba9876543210", expires_at: "2099-01-01T00:15:00Z", account: "acme" });
      },
    });
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null);
    broker(event({ abox: "call", id: 4, call: "handoff", name: "hello.begin", args: { name: "abox-test", return_path: "/elsewhere" } }, win));
    await settled(replies);
    expect(bodies).toEqual([{ name: "abox-test", return_path: "/settings/x/hello" }]);
    expect(assign).toHaveBeenCalledWith("/handoff/new?flow=fedcba9876543210");
    expect(replies[0]).toMatchObject({ id: 4, ok: true });
  });

  it("refuses a hand-off its extension does not declare, and says why the box refused one", async () => {
    const assign = vi.spyOn(browser, "assign").mockImplementation(() => undefined);
    const asked = fakeApi({ "/api/ops/hello.begin": () => json(403, { id: "a".repeat(16), error: "the box's repositories belong to acme and bob", kind: "refused" }) });
    const { win, replies } = frame();
    const broker = pageBroker({ id: "hello", ops: ["auth.status"] }, () => win, null);
    broker(event({ abox: "call", id: 1, call: "handoff", name: "hello.begin" }, win));
    await settled(replies);
    expect([...asked]).toEqual([]);
    const declared = pageBroker(PAGE, () => win, null);
    declared(event({ abox: "call", id: 2, call: "handoff", name: "hello.begin" }, win));
    await settled(replies, 2);
    expect(replies[1]).toEqual({ abox: "reply", id: 2, ok: false, error: { kind: "http", message: "the box's repositories belong to acme and bob", status: 403 } });
    expect(assign).not.toHaveBeenCalled();
  });

  it("passes an extension op's refused begin ({error}) on as a refusal and sends the window nowhere", async () => {
    const assign = vi.fn();
    const op = vi.fn(async () => ({ error: "the box already acts as a GitHub App" }));
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null, { op, awaitOp: vi.fn(), assign });
    broker(event({ abox: "call", id: 1, call: "handoff", name: "hello.begin" }, win));
    await settled(replies);
    expect(replies[0]).toEqual({ abox: "reply", id: 1, ok: false, error: { kind: "refused", message: "the box already acts as a GitHub App" } });
    expect(assign).not.toHaveBeenCalled();
  });

  it("passes a fresh-login refusal on as its kind", async () => {
    const op = vi.fn(async () => {
      throw new ApiFailure("fresh-login", "this needs a login of the last 10 minutes. Run abox web to open a fresh link", 403);
    });
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null, { op, awaitOp: vi.fn(), assign: vi.fn() });
    broker(event({ abox: "call", id: 1, call: "op", name: "hello.set_key", args: { key: "x" } }, win));
    await settled(replies);
    expect(replies[0]).toMatchObject({ ok: false, error: { kind: "fresh-login", status: 403 } });
  });

  it("drops a reply when the frame no longer holds the window that asked", async () => {
    let release: (value: unknown) => void = () => {};
    const op = vi.fn(() => new Promise((resolve) => (release = resolve)));
    const first = frame();
    const second = frame();
    let current = first.win;
    const broker = pageBroker(PAGE, () => current, null, { op, awaitOp: vi.fn(), assign: vi.fn() });
    broker(event({ abox: "call", id: 1, call: "op", name: "auth.status" }, first.win));
    await vi.waitFor(() => expect(op).toHaveBeenCalled());
    current = second.win;
    release({ secret: "x" });
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(first.replies).toEqual([]);
    expect(second.replies).toEqual([]);
  });

  it("opens an https link only after the admin's yes, from the UI, with noopener and noreferrer", async () => {
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    const asked: [string, string][] = [];
    let yes: (value: boolean) => void = () => {};
    const confirm = (url: string, host: string) => {
      asked.push([url, host]);
      return new Promise<boolean>((resolve) => (yes = resolve));
    };
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null, clientFor(PAGE.id, confirm));
    broker(event({ abox: "call", id: 1, call: "openLink", url: "https://github.com/apps/abox-test/installations/new" }, win));
    await vi.waitFor(() => expect(asked).toEqual([["https://github.com/apps/abox-test/installations/new", "github.com"]]));
    // one link at a time
    broker(event({ abox: "call", id: 2, call: "openLink", url: "https://github.com/" }, win));
    await settled(replies);
    expect(replies[0]).toMatchObject({ id: 2, ok: false, error: { kind: "refused" } });
    expect(open).not.toHaveBeenCalled();
    yes(true);
    await settled(replies, 2);
    expect(replies[1]).toEqual({ abox: "reply", id: 1, ok: true, result: { opened: true } });
    expect(open).toHaveBeenCalledExactlyOnceWith("https://github.com/apps/abox-test/installations/new", "_blank", "noopener,noreferrer");
    broker(event({ abox: "call", id: 3, call: "openLink", url: "https://github.com/" }, win));
    await vi.waitFor(() => expect(asked).toHaveLength(2));
    yes(false);
    await settled(replies, 3);
    expect(replies[2]).toEqual({ abox: "reply", id: 3, ok: true, result: { opened: false } });
    expect(open).toHaveBeenCalledTimes(1);
    // after a no, the next ask is refused for LINK_QUIET_MS, unasked; then asked again
    const now = Date.now();
    const clock = vi.spyOn(Date, "now").mockReturnValue(now);
    broker(event({ abox: "call", id: 4, call: "openLink", url: "https://github.com/" }, win));
    await settled(replies, 4);
    expect(replies[3]).toMatchObject({ id: 4, ok: false, error: { kind: "refused" } });
    expect(asked).toHaveLength(2);
    clock.mockReturnValue(now + LINK_QUIET_MS + 1);
    broker(event({ abox: "call", id: 5, call: "openLink", url: "https://github.com/" }, win));
    await vi.waitFor(() => expect(asked).toHaveLength(3));
    clock.mockRestore();
  });

  it("refuses a link that is not https or holds a user, without asking the admin", async () => {
    const confirm = vi.fn(() => Promise.resolve(true));
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null, clientFor(PAGE.id, confirm));
    const links = ["http://x", "javascript:alert(1)", "https://user:pw@github.com/", "https://token@github.com/", "data:text/html,hi", "/settings", 7];
    links.forEach((url, i) => broker(event({ abox: "call", id: i + 1, call: "openLink", url }, win)));
    await settled(replies, links.length);
    expect(replies.every((r) => !r.ok && r.error.kind === "refused")).toBe(true);
    // a UI that gives no confirm opens nothing
    const bare = pageBroker(PAGE, () => win, null, { op: vi.fn(), awaitOp: vi.fn(), assign: vi.fn() });
    bare(event({ abox: "call", id: 99, call: "openLink", url: "https://github.com/" }, win));
    await settled(replies, links.length + 1);
    expect(replies.at(-1)).toMatchObject({ id: 99, ok: false, error: { kind: "refused" } });
    expect(confirm).not.toHaveBeenCalled();
    expect(open).not.toHaveBeenCalled();
  });

  it("copies one line of plain text on the admin's click, from the UI's own document", async () => {
    const copied: string[] = [];
    const copy = vi.spyOn(browser, "copy").mockImplementation((text) => (copied.push(text), Promise.resolve(true)));
    const active = vi.spyOn(browser, "activated").mockReturnValue(true);
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null);
    broker(event({ abox: "call", id: 1, call: "copy", text: "sudo abox claude login" }, win));
    await settled(replies);
    expect(replies[0]).toEqual({ abox: "reply", id: 1, ok: true, result: { copied: true } });
    expect(copied).toEqual(["sudo abox claude login"]);
    // no click held: nothing copied
    active.mockReturnValue(false);
    broker(event({ abox: "call", id: 2, call: "copy", text: "sudo abox claude login" }, win));
    await settled(replies, 2);
    expect(replies[1]).toMatchObject({ id: 2, ok: false, error: { kind: "refused", message: "a page copies only on the admin's click" } });
    // the clipboard said no
    active.mockReturnValue(true);
    copy.mockResolvedValue(false);
    broker(event({ abox: "call", id: 3, call: "copy", text: "x" }, win));
    await settled(replies, 3);
    expect(replies[2]).toEqual({ abox: "reply", id: 3, ok: true, result: { copied: false } });
    expect(copy).toHaveBeenCalledTimes(2);
  });

  it("refuses a copy of more than one line, a control character, a bidirectional override or too long a text, unasked", async () => {
    const copy = vi.spyOn(browser, "copy").mockResolvedValue(true);
    vi.spyOn(browser, "activated").mockReturnValue(true);
    const { win, replies } = frame();
    const broker = pageBroker(PAGE, () => win, null);
    const texts = ["ls\nrm -rf /", "ls\r", "a\tb", "\u001b[31m", "x\u2028y", "abc\u202edcba", "\u2066x", "\u0085", "", "x".repeat(COPY_MAX + 1), 7, null];
    texts.forEach((text, i) => broker(event({ abox: "call", id: i + 1, call: "copy", text }, win)));
    await settled(replies, texts.length);
    expect(replies.every((r) => !r.ok && r.error.kind === "refused")).toBe(true);
    expect(copy).not.toHaveBeenCalled();
    expect(copyRefusal("x".repeat(COPY_MAX))).toBe("");
    expect(copyRefusal("sudo abox ext set claude-code models.default=anthropic/MODEL --yes")).toBe("");
    // a UI that gives no clipboard copies nothing
    const bare = pageBroker(PAGE, () => win, null, { op: vi.fn(), awaitOp: vi.fn(), assign: vi.fn() });
    bare(event({ abox: "call", id: 99, call: "copy", text: "ls" }, win));
    await settled(replies, texts.length + 1);
    expect(replies.at(-1)).toMatchObject({ id: 99, ok: false, error: { kind: "refused" } });
  });

  it("writes with the Clipboard API, else with a hidden field and the copy command", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    expect(await copyToClipboard("sudo abox claude login")).toBe(true);
    expect(writeText).toHaveBeenCalledWith("sudo abox claude login");
    writeText.mockRejectedValueOnce(new Error("not allowed"));
    const exec = vi.fn(() => true);
    Object.defineProperty(document, "execCommand", { value: exec, configurable: true });
    expect(await copyToClipboard("ls")).toBe(true);
    expect(exec).toHaveBeenCalledWith("copy");
    expect(document.querySelector("textarea")).toBeNull();
    Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
    exec.mockReturnValueOnce(false);
    expect(await copyToClipboard("ls")).toBe(false);
  });

  it("sends the theme to the frame", () => {
    const { win, replies } = frame();
    sendTheme(win, "dark");
    expect(replies).toEqual([{ abox: "theme", theme: "dark" }]);
  });
});
