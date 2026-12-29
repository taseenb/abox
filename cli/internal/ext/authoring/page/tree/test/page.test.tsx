// @vitest-environment jsdom
// The page's test, on the page kit's stub (test/kit/stub.js runs the kit's own abox.js beside it): the page is imported
// as the box places it, into a <main id="page">, and its calls are answered from a table, as the box answers them. Run
// it with vitest and jsdom (npm i -D vitest jsdom; npx vitest run). The author's tooling: test/ never ships.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { installStub } from "./kit/stub.js";

const MANIFEST = JSON.parse(readFileSync(join(import.meta.dirname, "..", "extension.json"), "utf8")) as { web?: { ops?: string[] } };

const ANSWERS = {
  "ext.status": { extensions: [{ id: "__ID__", installed: true, version: "0.1.0", units: [{ name: "__ID__.service", state: "active" }] }] },
  "__ID__.hello": (args: Record<string, unknown>) => ({ greeting: `Hello, ${String(args["name"] ?? "world")}!` }),
};

async function mount(answers: Record<string, unknown> = ANSWERS) {
  const calls = installStub(window, answers);
  document.body.innerHTML = `<main id="page"></main>`;
  vi.resetModules();
  await import("../page.ts");
  return calls;
}

afterEach(() => {
  delete (window as { abox?: unknown }).abox;
  document.body.innerHTML = "";
});

describe("__ID__'s page", () => {
  it("asks only what its manifest declares", () => {
    for (const name of Object.keys(ANSWERS)) expect(MANIFEST.web?.ops).toContain(name);
  });

  it("shows the extension's units, as ext.status says them", async () => {
    const calls = await mount();
    await vi.waitFor(() => expect(document.body.textContent).toContain("__ID__ 0.1.0 is installed."));
    expect(document.querySelector(".row .title")?.textContent).toBe("__ID__.service");
    expect(document.querySelector(".status.ok")?.textContent).toBe("active");
    expect(calls).toEqual([{ call: "op", name: "ext.status", args: { id: "__ID__" } }]);
  });

  it("asks its own op with the form, and shows the greeting", async () => {
    const calls = await mount();
    (document.querySelector("input[name=name]") as HTMLInputElement).value = "you";
    (document.querySelector("form") as HTMLFormElement).requestSubmit();
    await vi.waitFor(() => expect(document.body.textContent).toContain("Hello, you!"));
    expect(calls).toContainEqual({ call: "op", name: "__ID__.hello", args: { name: "you" } });
  });

  it("says a refusal as the kit's error", async () => {
    await mount({ ...ANSWERS, "ext.status": Object.assign(new Error("the box is down"), { kind: "http" }) });
    await vi.waitFor(() => expect(document.querySelector(".alert.error")?.textContent).toBe("http: the box is down"));
  });
});
