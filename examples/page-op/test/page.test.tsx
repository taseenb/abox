// @vitest-environment jsdom
// The page's test, on the page kit's stub (test/kit/stub.js runs the kit's own abox.js beside it), as `abox ext init
// --page` writes one: the page is imported as the box places it, into a <main id="page">, and its calls are answered
// from a table, as the box answers them. Run it with vitest and jsdom. The author's tooling: test/ never ships.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { installStub } from "./kit/stub.js";

const MANIFEST = JSON.parse(readFileSync(join(import.meta.dirname, "..", "extension.json"), "utf8")) as { web?: { ops?: string[] } };

const ANSWERS = {
  "ext.status": { extensions: [{ id: "page-op", installed: true, version: "0.1.0", risk: { level: "elevated", reasons: [] } }] },
  "page-op.note": (args: Record<string, unknown>) => ({ note: String(args["text"]), was: "an older note" }),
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

describe("page-op's page", () => {
  it("asks only what its manifest declares", () => {
    for (const name of Object.keys(ANSWERS)) expect(MANIFEST.web?.ops).toContain(name);
  });

  it("reads the box: the extension's version and risk, from ext.status", async () => {
    const calls = await mount();
    await vi.waitFor(() => expect(document.querySelector(".status.ok")?.textContent).toBe("version 0.1.0"));
    expect([...document.querySelectorAll(".row .value")].map((cell) => cell.textContent)).toEqual(["elevated"]);
    expect(calls).toEqual([{ call: "op", name: "ext.status", args: { id: "page-op" } }]);
  });

  it("asks its own write op with the form, and says what it kept", async () => {
    const calls = await mount();
    (document.querySelector("input[name=text]") as HTMLInputElement).value = "buy milk";
    (document.querySelector("form") as HTMLFormElement).requestSubmit();
    await vi.waitFor(() => expect(document.body.textContent).toContain(`Kept "buy milk" (it was "an older note").`));
    expect(calls).toContainEqual({ call: "op", name: "page-op.note", args: { text: "buy milk" } });
  });

  it("says a refusal as the kit's error", async () => {
    await mount({ ...ANSWERS, "page-op.note": Object.assign(new Error("a fresh login is needed"), { kind: "unauthorized" }) });
    (document.querySelector("input[name=text]") as HTMLInputElement).value = "x";
    (document.querySelector("form") as HTMLFormElement).requestSubmit();
    await vi.waitFor(() => expect(document.querySelector(".alert.error")?.textContent).toBe("unauthorized: a fresh login is needed"));
  });
});
