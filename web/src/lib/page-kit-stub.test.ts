import { afterEach, describe, expect, it } from "vitest";

import { installStub } from "../../kit/stub.js";
import { copyRefusal, linkOf } from "./page-broker";

/** The page kit's stub (web/kit/stub.js): the kit itself on a broker that answers from a table, as a page's test runs it. */

interface StubbedKit {
  op(name: string, args?: object): Promise<unknown>;
  openLink(url: string): Promise<unknown>;
  copy(text: string): Promise<unknown>;
  poll(id: string): Promise<unknown>;
  readonly returned: string | null;
  theme(): string;
  ui: { status(text: string, tone?: string): HTMLElement; command(text: string): HTMLElement };
}
const kit = () => (window as unknown as { abox: StubbedKit }).abox;

afterEach(() => {
  delete (window as unknown as { abox?: unknown }).abox;
});

describe("the page kit's stub", () => {
  it("answers from the table, calls a function answer with the args, and records each call", async () => {
    const calls = installStub(window, {
      "ext.status": { ok: true, extensions: [] },
      "hello.greet": (args: Record<string, unknown>) => ({ greeting: `hello, ${String(args.name)}` }),
    });
    await expect(kit().op("ext.status")).resolves.toEqual({ ok: true, extensions: [] });
    await expect(kit().op("hello.greet", { name: "you" })).resolves.toEqual({ greeting: "hello, you" });
    await expect(kit().openLink("https://example.com/")).resolves.toEqual({ opened: true });
    expect(calls).toEqual([
      { call: "op", name: "ext.status", args: {} },
      { call: "op", name: "hello.greet", args: { name: "you" } },
      { call: "openLink", url: "https://example.com/" },
    ]);
  });

  it("refuses an op the table does not declare, as the box does, and rejects with an answer's error kind", async () => {
    const down = Object.assign(new Error("the helper is down"), { kind: "unreachable" });
    const calls = installStub(window, { "backup.status": down, "hello.fail": () => Promise.reject(new Error("no")) });
    await expect(kit().op("config.read")).rejects.toMatchObject({ name: "AboxError", kind: "refused" });
    await expect(kit().op("backup.status")).rejects.toMatchObject({ name: "AboxError", kind: "unreachable", message: "the helper is down" });
    await expect(kit().op("hello.fail")).rejects.toMatchObject({ name: "AboxError", kind: "http", message: "no" });
    expect(calls.map((c) => c.name)).toEqual(["config.read", "backup.status", "hello.fail"]);
  });

  it("refuses the links the box refuses, in the UI's words, and opens the rest", async () => {
    installStub(window, {});
    const links = ["https://example.com/a?b=c", "http://example.com/", "https://user:pw@example.com/", "https://u@example.com/", "javascript:alert(1)", "not a url", `https://example.com/${"x".repeat(2048)}`];
    for (const url of links) {
      const want = linkOf(url);
      if (typeof want === "string") await expect(kit().openLink(url)).rejects.toMatchObject({ name: "AboxError", kind: "refused", message: want });
      else await expect(kit().openLink(url)).resolves.toEqual({ opened: true });
    }
  });

  it("refuses the copies the box refuses, in the UI's words, and copies the rest", async () => {
    const calls = installStub(window, {});
    const texts = ["sudo abox claude login", "two\nlines", "a\u202eb", "", "x".repeat(1001)];
    for (const text of texts) {
      const want = copyRefusal(text);
      if (want !== "") await expect(kit().copy(text)).rejects.toMatchObject({ name: "AboxError", kind: "refused", message: want });
      else await expect(kit().copy(text)).resolves.toEqual({ copied: true });
    }
    expect(calls[0]).toEqual({ call: "copy", text: "sudo abox claude login" });
  });

  it("draws a command with its Copy button: the copy is the text shown, Copied when it copied, selected when not", async () => {
    const calls = installStub(window, {});
    const box = kit().ui.command("sudo abox claude login");
    document.body.replaceChildren(box);
    expect(box.className).toBe("command");
    expect(box.querySelector("code")?.textContent).toBe("sudo abox claude login");
    const button = box.querySelector("button")!;
    expect(button.textContent).toBe("Copy");
    button.click();
    await expect.poll(() => button.textContent).toBe("Copied");
    expect(calls).toEqual([{ call: "copy", text: "sudo abox claude login" }]);
    // a refused copy selects the command, for the admin to copy it
    const long = kit().ui.command("x".repeat(1001));
    document.body.replaceChildren(long);
    long.querySelector("button")!.click();
    await expect.poll(() => long.querySelector("button")!.textContent).toBe("Selected");
    expect(document.getSelection()?.toString()).toBe("x".repeat(1001));
  });

  it("polls only the operation the page returned with, and answers it from the table", async () => {
    const op = "0123456789abcdef";
    const calls = installStub(window, { [op]: { done: true }, fedcba9876543210: { done: true } }, { returned: op });
    expect(kit().returned).toBe(op);
    await expect(kit().poll(op)).resolves.toEqual({ done: true });
    await expect(kit().poll("fedcba9876543210")).rejects.toMatchObject({ kind: "refused", message: "this page can follow only the operation it returned with" });
    expect(calls).toEqual([
      { call: "poll", op },
      { call: "poll", op: "fedcba9876543210" },
    ]);
    installStub(window, { [op]: { done: true } });
    expect(kit().returned).toBeNull();
    await expect(kit().poll(op)).rejects.toMatchObject({ kind: "refused" });
  });

  it("is the kit itself: its theme (light unless given) and its abox.ui", () => {
    installStub(window, {});
    expect(kit().theme()).toBe("light");
    expect(Object.isFrozen(kit())).toBe(true);
    expect(kit().ui.status("active", "ok").outerHTML).toBe('<span class="status ok"><span class="icon" data-icon="ok"></span>active</span>');
    installStub(window, {}, { theme: "dark" });
    expect(kit().theme()).toBe("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });
});
