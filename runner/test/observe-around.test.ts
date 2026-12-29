/** What the live answer says of the box around its runs: names, times and counts of two small files, and nothing else that is in them. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { around } from "../src/observe/around.js";

function rig(t: { after: (fn: () => void) => void }) {
  const dir = mkdtempSync(join(tmpdir(), "abox-around-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const paths = { requests: join(dir, "requests.json"), sessions: join(dir, "sessions") };
  mkdirSync(paths.sessions);
  return { dir, paths, write: (file: string, value: unknown) => writeFileSync(join(dir, file), typeof value === "string" ? value : JSON.stringify(value)) };
}

test("a box with no secrets proxy says nothing of requests; one with it and none yet says that there are none", (t) => {
  const r = rig(t);
  assert.deepEqual(around({ requests: join(r.dir, "no"), sessions: join(r.dir, "none") }), { sessions: [] });
  r.write("requests.json", { requests: [] });
  assert.deepEqual(around(r.paths), { requests: [], sessions: [] });
});

test("a request is a secret's name, a host, a minute and a count: any other field stays where it is, and a row that is not that is left out", (t) => {
  const r = rig(t);
  const good = { secret: "SERVICE_KEY", host: "service.example", minute: "2026-12-26T10:00:00Z", count: 3 };
  const bad = [null, 7, { ...good, secret: "a b" }, { ...good, secret: "k".repeat(200) }, { ...good, host: "service.example/v1?key=1" }, { ...good, host: "<b>" }, { ...good, minute: "soon" }, { ...good, count: "3" }, { ...good, count: 0 }, { ...good, count: 1.5 }];
  r.write("requests.json", { requests: [{ ...good, value: "k-live-1", path: "/v1/charges" }, ...bad] });
  assert.deepEqual(around(r.paths).requests, [{ ...good, minute: "2026-12-26T10:00:00.000Z" }]);
  // a binding's host may be a pattern, with its star in front
  r.write("requests.json", { requests: ["*.service.com", "api.*.com", "*"].map((host) => ({ ...good, host })) });
  assert.deepEqual(around(r.paths).requests?.map(({ host }) => host), ["*.service.com"]);
  r.write("requests.json", { requests: Array.from({ length: 80 }, (_none, n) => ({ ...good, count: n + 1 })) });
  assert.deepEqual([around(r.paths).requests?.length, around(r.paths).requests?.[0]?.count], [50, 31]);
  for (const text of ["", "{", "[]", "null", JSON.stringify({ requests: "x" }), JSON.stringify({ requests: [], more: "x".repeat(70_000) })]) {
    r.write("requests.json", text);
    assert.equal("requests" in around(r.paths), false, text.slice(0, 20));
  }
});

test("a session is its harness, where it is and since when: no folder, no title, no word of it, and at most eight", (t) => {
  const r = rig(t);
  const at = (n: number) => `2026-12-26T10:0${n}:00Z`;
  r.write("sessions/abox-dev-session-opencode-1.service.json", { harness: "OpenCode", project: "shop", started_at: at(2), title: "a prompt", folder: "/home/x" });
  r.write("sessions/abox-dev-session-claude-code-2.service.json", { harness: "Claude", repo: "acme/web", started_at: at(1) });
  assert.deepEqual(around(r.paths).sessions, [
    { harness: "Claude", repo: "acme/web", started_at: "2026-12-26T10:01:00.000Z" },
    { harness: "OpenCode", project: "shop", started_at: "2026-12-26T10:02:00.000Z" },
  ]);
  const bad = [{ harness: "<i>", repo: "acme/web", started_at: at(1) }, { harness: "Claude", started_at: at(1) }, { harness: "Claude", repo: "../x/y", started_at: at(1) }, { harness: "Claude", repo: "acme/web" }, { harness: "Claude", repo: "acme/web", project: "shop", started_at: at(1) }, "text"];
  bad.forEach((one, n) => r.write(`sessions/bad-${n}.json`, one));
  r.write("secret.json", { harness: "Claude", repo: "acme/api", started_at: at(1) });
  symlinkSync(join(r.dir, "secret.json"), join(r.paths.sessions, "link.json"));
  r.write("sessions/.half.tmp", { harness: "Claude", repo: "acme/api", started_at: at(1) });
  assert.equal(around(r.paths).sessions?.length, 2);
  for (let n = 0; n < 10; n++) r.write(`sessions/a${n}.json`, { harness: "Claude", repo: "acme/web", started_at: at(3) });
  assert.equal(around(r.paths).sessions?.length, 8);
});
