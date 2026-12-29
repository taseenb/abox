// The repo host (services/host.ts) on a socket of this machine, its folder a test's: no box, no abox. npm test runs it
// (Node 26): __CONTRACT__'s conformance check (contracts/__CONTRACT__/check.ts, a copy of abox's) against a repository of
// repos.json, the draft it opens kept in changes.json, and a remote_base agentd would refuse.
import assert from "node:assert/strict";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { after, before, test } from "node:test";
import { type Child, folder, get, run, start } from "./run.ts";

const root = join(import.meta.dirname, "..");
const tmp = folder();
const socket = join(tmp.dir, "__SLUG__.sock");
const data = join(tmp.dir, "__ID__");
let host: Child | undefined;

before(async () => {
  mkdirSync(data, { recursive: true });
  writeFileSync(join(data, "repos.json"), JSON.stringify({ "acme/web": { default_branch: "main", files: { "package.json": "{}\n" } } }));
  host = start(join(root, "services", "host.ts"), [socket, data, "https://git.example.com/"]);
  await host.line(/^listening /);
});

after(() => {
  host?.process.kill("SIGTERM");
  tmp.remove();
});

test("the host passes __CONTRACT__'s conformance check, and keeps the change it opened", async () => {
  const r = await run(join(root, "contracts", "__CONTRACT__", "check.ts"), [socket, "acme/web"]);
  assert.equal(r.code, 0, r.out);
  const { changes } = JSON.parse(readFileSync(join(data, "changes.json"), "utf8")) as { changes: Array<Record<string, unknown>> };
  assert.deepEqual(changes.map((c) => [c.id, c.head, c.state]), [["acme/web#1", "abox-check", "open"]]);
  assert.deepEqual((await get(socket, "/changes?slug=acme%2Fweb&state=all&since=2999-01-01T00%3A00%3A00Z")).body, { changes: [] }, "none updated since");
  assert.deepEqual((await get(socket, "/repo/remote?slug=acme%2Fweb")).body, { url: "https://git.example.com/acme/web.git" });
  assert.deepEqual((await get(socket, "/repo/files?slug=acme%2Fweb&names=package.json")).body,
    { empty: false, root: [{ name: "package.json", type: "file" }], files: [{ name: "package.json", text: "{}\n" }] });
});

test("a remote_base that is not https:// is refused at the start", async () => {
  const r = await run(join(root, "services", "host.ts"), [join(tmp.dir, "other.sock"), data, "http://git.example.com/"]);
  assert.equal(r.code, 2, r.out);
  assert.match(r.out, /is not an https:\/\/ URL/);
});
