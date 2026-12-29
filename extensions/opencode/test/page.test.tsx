import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { installStub } from "../../../web/kit/stub.js";

/** The opencode extension's page, run as its frame runs it on a stub of the page kit: it asks the harness's admin
 * tree operations (harness.files_*); a write is planned, then applied with the plan's digest. */

const DIR = join(import.meta.dirname, "..", "..", "..", "extensions", "opencode");
const WEB = join(DIR, "web");
const read = (name: string) => readFileSync(join(WEB, name), "utf8");
const BODY = /<body>([\s\S]*)<\/body>/.exec(read("index.html"))?.[1] ?? "";
const SCRIPT = read("app.js");

const LIST = {
  source: "/home/admin/.abox/opencode",
  deployed: "/etc/abox/opencode",
  problems: [] as string[],
  pieces: [
    { kind: "command", name: "deploy", origin: "you", state: "applied" },
    { kind: "agent", name: "lead", origin: "abox" },
    { kind: "plugin", name: "hindsight-opencode2", origin: "hindsight" },
  ],
};

class KitError extends Error {
  kind: string;
  constructor(kind: string, message: string) {
    super(message);
    this.name = "AboxError";
    this.kind = kind;
  }
}

type Answer = (args: Record<string, unknown>) => Promise<unknown>;

function page(ops: Record<string, Answer>) {
  const calls: { name: string; args: Record<string, unknown> }[] = [];
  installStub(window, {});
  vi.stubGlobal("abox", {
    ui: abox.ui,
    op: (name: string, args: Record<string, unknown> = {}) => {
      calls.push({ name, args });
      const found = ops[name];
      return found === undefined ? Promise.reject(new KitError("refused", `no answer for ${name}`)) : found(args);
    },
    returned: null,
    theme: () => "light",
    onTheme: () => undefined,
  });
  document.body.innerHTML = BODY;
  (0, eval)(SCRIPT);
  return calls;
}

const planned = { digest: "d1", plan: { valid: true, problems: [], diff: ["+ commands/deploy.md"] } };
const applied = { plan: planned.plan, applied: true, restarted: ["opencode"] };

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("the opencode extension's page", () => {
  it("declares exactly the admin tree's operations it asks, and loads the kit", () => {
    const manifest = JSON.parse(readFileSync(join(DIR, "extension.json"), "utf8")) as { web?: { ops?: string[] } };
    expect(manifest.web?.ops).toEqual(["harness.files_list", "harness.files_read", "harness.files_write", "harness.files_remove"]);
    expect(read("index.html")).toContain('<script src="/kit/abox.js"></script>');
    for (const name of SCRIPT.match(/"harness\.files_[a-z]+"/g) ?? []) expect(manifest.web?.ops).toContain(JSON.parse(name));
  });

  it("lists the pieces by kind, with their origin; only yours are editable", async () => {
    page({ "harness.files_list": () => Promise.resolve(LIST) });
    await screen.findByText("deploy");
    expect(screen.getByText(LIST.source)).toBeTruthy();
    const piece = screen.getByText("deploy").closest("li") as HTMLElement;
    expect(within(piece).getByText("yours")).toBeTruthy();
    expect(within(piece).getByRole("button", { name: "Edit" })).toBeTruthy();
    const plugin = screen.getByText("hindsight-opencode2").closest("li") as HTMLElement;
    expect(within(plugin).getByText("extension hindsight")).toBeTruthy();
    expect(within(plugin).queryByRole("button")).toBeNull();
  });

  it("says the problems config sync refuses", async () => {
    page({ "harness.files_list": () => Promise.resolve({ ...LIST, problems: ["command x: no front matter"] }) });
    expect(await screen.findByText("command x: no front matter")).toBeTruthy();
  });

  it("edits a piece: read, plan, then apply with the plan's digest", async () => {
    const calls = page({
      "harness.files_list": () => Promise.resolve(LIST),
      "harness.files_read": () => Promise.resolve({ kind: "command", name: "deploy", path: "/p/deploy.md", exists: true, text: "old", bytes: 3 }),
      "harness.files_write": (args) => Promise.resolve(args.step === "plan" ? planned : applied),
    });
    fireEvent.click(within((await screen.findByText("deploy")).closest("li") as HTMLElement).getByRole("button", { name: "Edit" }));
    const area = (await screen.findByLabelText("command deploy")) as HTMLTextAreaElement;
    expect(area.value).toBe("old");
    fireEvent.input(area, { target: { value: "new" } });
    fireEvent.click(screen.getByRole("button", { name: "Plan" }));
    expect(await screen.findByText("+ commands/deploy.md")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("command deploy is written. Restarted: opencode."));
    const writes = calls.filter((c) => c.name === "harness.files_write");
    expect(writes.map((c) => c.args)).toEqual([
      { kind: "command", name: "deploy", text: "new", step: "plan" },
      { kind: "command", name: "deploy", text: "new", step: "apply", digest: "d1" },
    ]);
  });

  it("does not apply a plan with problems", async () => {
    page({
      "harness.files_list": () => Promise.resolve(LIST),
      "harness.files_read": () => Promise.resolve({ kind: "config", name: "", path: "/p/opencode.jsonc", exists: true, text: "{", bytes: 1 }),
      "harness.files_write": () => Promise.resolve({ digest: "d2", plan: { valid: false, problems: [{ message: "opencode.jsonc: not JSON" }], diff: [] } }),
    });
    fireEvent.click(await screen.findByRole("button", { name: "Edit opencode.jsonc" }));
    await screen.findByLabelText("opencode.jsonc");
    fireEvent.click(screen.getByRole("button", { name: "Plan" }));
    expect(await screen.findByText("opencode.jsonc: not JSON")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Apply" })).toBeNull();
  });

  it("removes a piece through a plan", async () => {
    const calls = page({
      "harness.files_list": () => Promise.resolve(LIST),
      "harness.files_remove": (args) => Promise.resolve(args.step === "plan" ? planned : applied),
    });
    fireEvent.click(within((await screen.findByText("deploy")).closest("li") as HTMLElement).getByRole("button", { name: "Remove" }));
    fireEvent.click(await screen.findByRole("button", { name: "Apply" }));
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("The command deploy is removed"));
    expect(calls.filter((c) => c.name === "harness.files_remove").map((c) => c.args)).toEqual([
      { kind: "command", name: "deploy", step: "plan" },
      { kind: "command", name: "deploy", step: "apply", digest: "d1" },
    ]);
  });

  it("refuses a bad new piece's name and opens a good one's skeleton", async () => {
    page({
      "harness.files_list": () => Promise.resolve(LIST),
      "harness.files_read": () => Promise.resolve({ kind: "command", name: "ship", path: "/p/ship.md", exists: false, text: "skeleton", bytes: 0 }),
    });
    await screen.findByText("deploy");
    const form = document.getElementById("new") as HTMLFormElement;
    (form.querySelector("select") as HTMLSelectElement).value = "command";
    (form.querySelector("input") as HTMLInputElement).value = "Bad Name";
    fireEvent.submit(form);
    expect(screen.getByText(/A name is lower case/)).toBeTruthy();
    (form.querySelector("input") as HTMLInputElement).value = "ship";
    fireEvent.submit(form);
    expect(((await screen.findByLabelText("command ship")) as HTMLTextAreaElement).value).toBe("skeleton");
  });

  it("says a list it cannot read", async () => {
    page({ "harness.files_list": () => Promise.reject(new KitError("http", "the helper is down")) });
    expect(await screen.findByText(/Could not list the OpenCode customisations: the helper is down/)).toBeTruthy();
  });
});
