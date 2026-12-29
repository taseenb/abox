import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { installStub } from "../../../web/kit/stub.js";

/** The claude-code extension's page, run as its frame runs it on the page kit's stub: it reads Claude Code's own sign-in
 * status (harness.signin), what runs and the models (harness.status), and seals an Anthropic API key (provider.login).
 * It never signs in: the login and the logout are commands in copy boxes. It never draws a key. */

const DIR = join(import.meta.dirname, "..");
const WEB = join(DIR, "web");
const read = (name: string) => readFileSync(join(WEB, name), "utf8");
const HTML = read("index.html");
const BODY = /<body>([\s\S]*)<\/body>/.exec(HTML)?.[1] ?? "";
const SCRIPT = read("app.js");
const MANIFEST = JSON.parse(readFileSync(join(DIR, "extension.json"), "utf8")) as { name: string; web?: { ops?: string[] } };

// the ops' fixtures, the Go types' JSON (read, not imported: an extension imports no package, a test only vitest's)
const fixture = (name: string) => JSON.parse(readFileSync(join(DIR, "..", "..", "cli", "testdata", "golden", "ops", name), "utf8")) as unknown;
const signinFixture = fixture("harness-signin.json") as { id: string; name: string; signin: boolean; output: string; exit: number };
const statusFixture = fixture("harness-status.json") as { harnesses: { id: string }[] };

const OPS = ["harness.signin", "harness.status", "provider.login"];
const KEY = "sk-ant-api03-not-a-real-key";
const CLAUDE = statusFixture.harnesses.find((h) => h.id === "claude-code")!;

type Answers = Record<string, unknown>;
const ANSWERS: Answers = {
  "harness.signin": signinFixture,
  "harness.status": { default: "opencode", harnesses: [CLAUDE] },
  "provider.login": { sealed: true, applied: true, restarted: ["abox-claude-code.service"] },
};
const failure = (kind: string, message: string) => Object.assign(new Error(message), { kind });

function mount(answers: Answers = {}) {
  const calls = installStub(window, { ...ANSWERS, ...answers }) as { call: string; name?: string; args?: Record<string, unknown>; text?: string; url?: string }[];
  document.body.innerHTML = BODY;
  (0, eval)(SCRIPT);
  return calls;
}
const text = () => document.body.textContent ?? "";
const section = (id: string) => document.getElementById(id) as HTMLElement;
const settled = () => expect.poll(() => section("signin").querySelector("#signin-state") !== null || section("signin").querySelector(".alert.error") !== null).toBe(true);
const commands = () => [...document.querySelectorAll(".command code")].map((c) => c.textContent);
const copyOf = (command: string) => [...document.querySelectorAll(".command")].find((box) => box.querySelector("code")?.textContent === command)!.querySelector("button")!;

afterEach(() => {
  delete (window as { abox?: unknown }).abox;
  document.body.innerHTML = "";
});

describe("the claude-code page", () => {
  it("declares exactly the ops it asks, loads the kit, and is titled Claude", () => {
    expect(MANIFEST.web?.ops).toEqual(OPS);
    for (const name of SCRIPT.match(/abox\.op\("([a-z_.]+)"/g) ?? []) expect(OPS).toContain(/"(.+)"/.exec(name)![1]);
    expect(HTML).toContain('<script src="/kit/abox.js"></script>');
    expect(HTML).toMatch(/<title>Claude<\/title>/);
    expect(MANIFEST.name).toBe("Claude");
    expect(HTML + SCRIPT).not.toMatch(/sk-ant-/);
  });

  it("draws Claude Code's own answer: signed in, with the account", async () => {
    const calls = mount();
    await settled();
    expect(section("signin-state").textContent).toBe("Signed in subscription: max as dev@example.com (Acme)");
    expect(section("signin-state").querySelector(".status.ok")).not.toBeNull();
    expect(calls).toContainEqual({ call: "op", name: "harness.signin", args: { id: "claude-code" } });
    expect(section("signin").querySelector("h2")?.textContent).toBe("Sign-in");
    expect(section("signin").querySelector("pre")).toBeNull();
  });

  it("draws a signed-out answer, and an answer it cannot read as Claude Code's words, with its exit code", async () => {
    mount({ "harness.signin": { ...signinFixture, output: '{"loggedIn": false}\n', exit: 1 } });
    await settled();
    expect(section("signin-state").textContent).toBe("Not signed in");
    expect(section("signin-state").querySelector(".status.warn")).not.toBeNull();

    document.body.innerHTML = "";
    mount({ "harness.signin": { ...signinFixture, output: "Not logged in. Run claude auth login.", exit: 1 } });
    await settled();
    expect(section("signin-state").textContent).toBe("Claude Code answered with exit code 1");
    expect(section("signin").querySelector("pre.answer")?.textContent).toBe("Not logged in. Run claude auth login.");
  });

  it("says when the box did not answer, and Check again asks again", async () => {
    let asked = 0;
    const calls = mount({
      "harness.signin": () => {
        asked += 1;
        if (asked === 1) throw failure("unreachable", "the admin helper is down");
        return signinFixture;
      },
    });
    await settled();
    expect(section("signin").querySelector(".alert.error")?.textContent).toBe("The box could not read whether Claude is signed in: the admin helper is down");
    const check = [...section("signin").querySelectorAll("button")].find((b) => b.textContent === "Check again")!;
    check.click();
    await expect.poll(() => section("signin").querySelector("#signin-state")?.textContent).toContain("Signed in");
    expect(calls.filter((c) => c.name === "harness.signin")).toHaveLength(2);
    expect(calls.filter((c) => c.name === "harness.status")).toHaveLength(2);
  });

  it("never signs in: the login and the logout are commands, and their Copy buttons copy them", async () => {
    const calls = mount();
    await settled();
    expect(commands()).toEqual(expect.arrayContaining(["sudo abox claude login", "sudo abox claude logout"]));
    copyOf("sudo abox claude login").click();
    copyOf("sudo abox claude logout").click();
    await expect.poll(() => calls.filter((c) => c.call === "copy")).toEqual([
      { call: "copy", text: "sudo abox claude login" },
      { call: "copy", text: "sudo abox claude logout" },
    ]);
    await expect.poll(() => copyOf("sudo abox claude login").textContent).toBe("Copied");
    expect(calls.filter((c) => c.call === "op").map((c) => c.name).sort()).toEqual(["harness.signin", "harness.status"]);
  });

  it("seals the key through provider.login for anthropic, clears the field, and never draws the key", async () => {
    const calls = mount();
    await settled();
    expect(section("key").textContent).toContain("No key sealed");
    const input = section("key").querySelector("input") as HTMLInputElement;
    expect(input.type).toBe("password");
    input.value = KEY;
    (section("key").querySelector("form") as HTMLFormElement).requestSubmit();
    expect(input.value).toBe("");
    await expect.poll(() => calls.find((c) => c.name === "provider.login")).toEqual({ call: "op", name: "provider.login", args: { id: "anthropic", key: KEY, test: true } });
    await expect.poll(() => calls.filter((c) => c.name === "harness.signin")).toHaveLength(2);
    expect(document.body.innerHTML).not.toContain(KEY);
    expect(document.body.innerHTML).not.toMatch(/sk-ant-/);
  });

  it("says what sealing a key asks: a fresh login, a pasted key, a passing test", async () => {
    mount({ "provider.login": failure("fresh-login", "a login of the last 10 minutes is needed") });
    await settled();
    const submit = (value: string) => {
      (section("key").querySelector("input") as HTMLInputElement).value = value;
      (section("key").querySelector("form") as HTMLFormElement).requestSubmit();
    };
    const said = () => section("key").querySelector("[role=status]")?.textContent;
    submit("   ");
    expect(said()).toBe("Paste a key first.");
    submit(KEY);
    await expect.poll(said).toBe("abox asks for a login of the last 10 minutes to seal a key. Open a fresh link (abox web), then paste the key again.");

    document.body.innerHTML = "";
    mount({ "provider.login": { sealed: true, applied: false, restarted: [], probe: { ok: false, verdict: "the key was refused" } } });
    await settled();
    submit(KEY);
    await expect.poll(said).toBe("Sealed. It wins over a sign-in. Its test failed: the key was refused. The box's configuration is not applied yet: sudo abox config sync applies it.");
    expect(document.body.innerHTML).not.toContain(KEY);
  });

  it("with a sealed key: says it wins over a sign-in, and shows how to remove it", async () => {
    mount({ "harness.signin": { ...signinFixture, sealed: "provider_anthropic" } });
    await settled();
    expect(section("signin").querySelector(".alert.warn")?.textContent).toContain("An Anthropic API key is sealed (provider_anthropic). It wins over a sign-in");
    expect(section("key").textContent).toContain("A key is sealed");
    expect(section("key").querySelector("button[type=submit]")?.textContent).toBe("Replace the key");
    expect(commands()).toContain("sudo abox provider logout anthropic");
  });

  it("asks nothing of GitHub: no owners, no logins", async () => {
    mount();
    await settled();
    expect(document.getElementById("owners")).toBeNull();
    expect(text()).not.toMatch(/owner|GitHub/i);
  });

  it("draws the models with their key state, and what runs: the pins, the policy, the service", async () => {
    mount();
    await settled();
    const rows = [...section("models").querySelectorAll("li")].map((li) => li.textContent);
    expect(rows).toEqual(["defaultanthropic/claude-sonnet-5-5sign-in", "triageopenai/gpt-6-minino key"]);
    expect(section("models").querySelector("li:last-child .status.warn")).not.toBeNull();
    const runs = section("runs").textContent ?? "";
    expect(runs).toContain("@anthropic-ai/claude-code");
    expect(runs).toContain("2.1.3 2.1.1, not the pin");
    expect(runs).toContain("/etc/abox/claude-code/managed-settings.json");
    expect(runs).toContain("active");
    expect(runs).toContain("hindsight");
  });

  it("says when Claude is not installed, and opens Anthropic's terms through the UI", async () => {
    const calls = mount({ "harness.status": { default: "opencode", harnesses: [] } });
    await settled();
    expect(section("runs").querySelector(".alert.error")?.textContent).toBe("The box could not read what runs Claude: Claude is not installed");
    const terms = [...section("terms").querySelectorAll("button")].find((b) => b.textContent === "Anthropic's terms for Claude Code")!;
    terms.click();
    await expect.poll(() => calls.filter((c) => c.call === "openLink")).toEqual([{ call: "openLink", url: "https://code.claude.com/docs/en/legal-and-compliance" }]);
    expect(text()).toContain("A Claude subscription is for one person's own use");
  });
});
