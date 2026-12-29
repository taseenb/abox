// OpenCode's client is the opencode extension's own: pinned in its packages.npm at the version the
// runner's tests use, unpacked where opencode.ts loads it by its absolute path (OPENCODE_CLIENT_MODULE: a test's copy),
// and not a package the core's runner ships (a devDependency: the box's `npm ci --omit=dev` leaves it out).
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { CLIENT_MODULE, loadClient, makeClient } from "../src/opencode.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const json = (rel: string): Record<string, any> => JSON.parse(readFileSync(join(ROOT, rel), "utf8"));

test("opencode pins its client in packages.npm (the runner's devDependency's version and lock integrity) where it loads it", () => {
  const pins = json("extensions/opencode/extension.json").packages.npm as Array<{ name: string; version: string; integrity: Record<string, string>; to: string }>;
  const pin = pins.find((p) => p.name === "@opencode/client");
  assert.ok(pin, "extension.json's packages.npm pins @opencode/client");
  const runner = json("runner/package.json");
  assert.equal(runner.dependencies["@opencode/client"], undefined, "the runner ships no OpenCode client");
  assert.equal(pin.version, runner.devDependencies["@opencode/client"]);
  const locked = json("runner/package-lock.json").packages["node_modules/@opencode/client"];
  assert.equal(locked.version, pin.version);
  assert.deepEqual(pin.integrity, { any: locked.integrity });
  assert.equal(pin.to, "/opt/abox/opencode/client/");
  assert.ok(CLIENT_MODULE.startsWith(pin.to), `${CLIENT_MODULE} is in the pin's folder`);
});

test("the client is the module at OPENCODE_CLIENT_MODULE, else the pin's; one without OpenCode.make is refused", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-opencode-client-"));
  try {
    const fake = join(dir, "client.mjs");
    writeFileSync(fake, "export const OpenCode = { make: (options) => ({ options }) };\n");
    const made = makeClient(await loadClient(fake), "http://127.0.0.1:1", "pw") as unknown as { options: { baseUrl: string; headers: Record<string, string> } };
    assert.equal(made.options.baseUrl, "http://127.0.0.1:1");
    assert.equal(made.options.headers.authorization, `Basic ${Buffer.from("opencode:pw").toString("base64")}`);
    const empty = join(dir, "empty.mjs");
    writeFileSync(empty, "export const other = 1;\n");
    await assert.rejects(loadClient(empty), new RegExp(`${empty} exports no OpenCode.make`));
    // the tests' default is the runner's copy (test/isolate-host.ts); unset, the box's pin: on a developer's machine it
    // is missing and named, on a box it is there and loads
    assert.match(String(process.env.OPENCODE_CLIENT_MODULE), /runner\/node_modules\/@opencode\/client\//);
    const saved = process.env.OPENCODE_CLIENT_MODULE;
    delete process.env.OPENCODE_CLIENT_MODULE;
    try {
      if (existsSync(CLIENT_MODULE)) assert.equal(typeof (await loadClient()).OpenCode.make, "function");
      else await assert.rejects(loadClient(), (error: Error) => error.message.includes(CLIENT_MODULE));
    } finally {
      process.env.OPENCODE_CLIENT_MODULE = saved;
    }
    assert.equal(typeof (await loadClient()).OpenCode.make, "function");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
