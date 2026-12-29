// The trigger source (services/source.ts) on a socket of this machine, its folder a test's: no box, no abox. npm test
// runs it (Node 26): __CONTRACT__'s conformance check (contracts/__CONTRACT__/check.ts, a copy of abox's) on an item
// dropped into the inbox, then the round trip: the item out of `items`, the cursor past it, a retry given again, and the
// check's reply and status in the outbox.
import assert from "node:assert/strict";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { after, before, test } from "node:test";
import { type Child, folder, get, run, start } from "./run.ts";

const root = join(import.meta.dirname, "..");
const tmp = folder();
const socket = join(tmp.dir, "__SLUG__.sock");
const data = join(tmp.dir, "__ID__");
let source: Child | undefined;

// drop: an item's file into the inbox, as root does on a box (written beside it, then moved in whole there)
function drop(name: string, item: Record<string, unknown>): void {
  writeFileSync(join(data, "inbox", name), JSON.stringify(item));
}

before(async () => {
  mkdirSync(join(data, "inbox"), { recursive: true });
  drop("0001.json", { id: "1", repo: "acme/web", thread: "readme", person: "alice", body: "Fix the README's install line" });
  source = start(join(root, "services", "source.ts"), [socket, data]);
  await source.line(/^listening /);
});

after(() => {
  source?.process.kill("SIGTERM");
  tmp.remove();
});

test("the source passes __CONTRACT__'s conformance check, its reply and status in the outbox", async () => {
  const r = await run(join(root, "contracts", "__CONTRACT__", "check.ts"), [socket, "readme", "acme/web"]);
  assert.equal(r.code, 0, r.out);
  const lines = readFileSync(join(data, "outbox.jsonl"), "utf8").trim().split("\n").map((l) => JSON.parse(l) as Record<string, unknown>);
  assert.deepEqual(lines.map((l) => [l.kind, l.thread, l.kind === "status" ? l.state : l.run_id]), [
    ["reply", "readme", "abox-check"],
    ["status", "readme", "idle"],
  ]);
});

test("an inbox file is a signal: the cursor moves past it, and a retry gives it again", async () => {
  const first = (await get(socket, "/items")).body;
  assert.equal(first.cursor, "0001.json");
  assert.deepEqual(first.items, [{
    id: "1", source: "__ID__", thread: "readme", thread_short: "readme", kind: "command", text: "Fix the README's install line",
    person: { id: "alice", name: "alice" }, reply_to: "readme", repo: "acme/web", at: (first.items as Array<{ at: string }>)[0]?.at,
  }]);
  assert.deepEqual((await get(socket, "/items?after=0001.json")).body, { items: [], cursor: "0001.json" });

  drop("0002.json", { id: "2", repo: "acme/web", thread: "readme", person: "mallory", body: "and mine" });
  const next = (await get(socket, "/items?after=0001.json")).body;
  assert.deepEqual((next.items as Array<{ id: string; person: { id: string } }>).map((i) => [i.id, i.person.id]), [["2", "mallory"]]);
  // the core could not settle item 1: acknowledged with it to give again, the cursor goes back before it
  const acked = (await get(socket, "/items?after=0002.json&retry=1&limit=0")).body;
  assert.deepEqual(acked, { items: [], cursor: "" });
  const again = (await get(socket, `/items?after=${acked.cursor}`)).body;
  assert.deepEqual((again.items as Array<{ id: string }>).map((i) => i.id), ["1", "2"]);
  // the thread's context: its first item, the later ones its comments
  const context = (await get(socket, "/threads/context?thread=readme")).body;
  assert.equal(context.title, "Fix the README's install line");
  assert.deepEqual(context.comments, [{ author: "mallory", at: (again.items as Array<{ at: string }>)[1]?.at, body: "and mine" }]);
});
