/** A run's files in its trail: what the workspace helper found, as names and numbers of lines, only what is new. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { RunFiles } from "../src/daemon/files.js";
import type { Deps } from "../src/daemon/deps.js";
import { TrailWriter } from "../src/run/trail.js";
import type { ActiveRun } from "../src/state.js";
import { readFiles, type TreeFiles } from "../src/workspace-proto.js";
import { invented } from "./invented.js";

const RUN = { run_id: "20261226T100000000Z-abcd1234", thread: "o/web#1", repo: "o/web" };
const SECRET = invented("k-live-", 20);
const file = (path: string, added: number | null = 1, how: "added" | "edited" | "deleted" = "edited") => ({ path, how, added, removed: 0 });

function rig(t: { after: (fn: () => void) => void }) {
  const dir = mkdtempSync(join(tmpdir(), "abox-run-files-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const logs: Array<Record<string, unknown>> = [];
  const make = () => new TrailWriter({ dir, secrets: () => [SECRET], log: (event) => logs.push(event), now: () => "2026-12-26T10:00:00.000Z" });
  const records = (): Array<Record<string, any>> => {
    try {
      return readFileSync(join(dir, `${RUN.run_id}.jsonl`), "utf8").trim().split("\n").map((line) => JSON.parse(line));
    } catch {
      return [];
    }
  };
  return { make, records, logs };
}

test("a run's trail says once what its repository has, and then only what changed, also after agentd starts again", (t) => {
  const r = rig(t);
  let writer = r.make();
  assert.equal(writer.wantsTree(RUN, "o/web"), true);
  const tree = { paths: ["README.md", "src/a.ts", `keys/${SECRET}`], more: 4 };
  writer.noteFiles(RUN, "o/web", { files: [], more: 0, tree });
  writer.noteFiles(RUN, "o/web", { files: [file("src/a.ts")], more: 0 });
  writer.noteFiles(RUN, "o/web", { files: [file("src/a.ts")], more: 0 });
  assert.equal(writer.wantsTree(RUN, "o/web"), false);
  assert.equal(writer.wantsTree(RUN, "o/api"), true);
  assert.equal(r.records().length, 2, "nothing new writes nothing");
  writer = r.make();
  assert.equal(writer.wantsTree(RUN, "o/web"), false);
  writer.noteFiles(RUN, "o/web", { files: [file("src/a.ts")], more: 0 });
  writer.noteFiles(RUN, "o/web", { files: [file("src/b.ts", 7, "added"), file(`src/${SECRET}.ts`)], more: 0 });
  const [first, second, third, fourth, ...others] = r.records();
  assert.deepEqual([first?.kind, first?.member, first?.paths, first?.more, first?.session, first?.agent, first?.n], ["tree", "o/web", ["README.md", "src/a.ts"], 5, "", null, 1]);
  assert.deepEqual([second?.kind, second?.files], ["files", [file("src/a.ts")]]);
  assert.deepEqual([third?.files, third?.more], [[file("src/b.ts", 7, "added")], 1], "a name with a secret is counted, never written");
  assert.deepEqual([fourth?.files, fourth?.gone], [[], ["src/a.ts"]]);
  assert.equal(others.length, 0);
  assert.ok(!JSON.stringify(r.records()).includes(SECRET));
});

test("a long list goes in several records, each one that the web server serves whole", (t) => {
  const r = rig(t);
  const paths = Array.from({ length: 96 }, (_none, n) => `packages/${"x".repeat(150)}/f${n}.ts`);
  r.make().noteFiles(RUN, "o/web", { files: paths.map((path) => file(path)), more: 0, tree: { paths, more: 0 } });
  const records = r.records();
  for (const kind of ["tree", "files"]) {
    const mine = records.filter((record) => record.kind === kind);
    assert.deepEqual(mine.flatMap((record) => record.paths ?? record.files.map((one: { path: string }) => one.path)), paths);
    assert.ok(mine.length > 2 && mine.every((record) => JSON.stringify(record).length < 8192 && (record.paths ?? record.files).length <= 50));
  }
});

test("the helper's answer is data: one that is no list of files is refused", () => {
  const good = { files: [file("a", null)], more: 0 };
  assert.deepEqual(readFiles({ ...good, extra: 1 }), good);
  assert.deepEqual(readFiles({ ...good, tree: { paths: ["a"], more: 1 } }), { ...good, tree: { paths: ["a"], more: 1 } });
  const bad: Record<string, unknown>[] = [
    {}, { files: "a", more: 0 }, { files: [], more: -1 }, { files: [{ ...file("a"), how: "x" }], more: 0 }, { files: [{ ...file("a"), added: "1" }], more: 0 }, { files: [null], more: 0 },
    { files: [file("")], more: 0 }, { files: Array.from({ length: 151 }, () => file("a")), more: 0 }, { ...good, tree: null }, { ...good, tree: { paths: [7], more: 0 } },
    { ...good, tree: { paths: Array.from({ length: 97 }, () => "a"), more: 0 } },
  ];
  for (const one of bad) assert.equal(readFiles(one), undefined, JSON.stringify(one).slice(0, 80));
});

test("the files are read when the agents did something, of each of a project's repositories, and a failure is said once", async (t) => {
  const r = rig(t);
  const asked: Array<Record<string, unknown>> = [];
  let answer: () => Promise<TreeFiles> = async () => ({ files: [file("a.ts")], more: 0 });
  let held = true;
  const repo = (slug: string) => ({ slug, base: "main" });
  const run = { ...RUN, phase: "building", branch: "b", slot: 2, project: "shop", members: [{ repo: "o/web", folder: "web" }, { repo: "o/api", folder: "api" }], areas: ["web/src", "api"], started_at: "2026-12-26T09:00:00Z", last_progress_at: "2026-12-26T09:00:00Z" } as unknown as ActiveRun & { last_activity_at?: string };
  const d = {
    config: { repos: [repo("o/web"), repo("o/api")], projects: [] },
    paths: { reposRoot: "/" },
    store: { get: () => (held ? run : null) },
    git: { forRepo: () => ({ tryRun: async () => ({ code: 0, stdout: "f".repeat(40) }) }) },
    trailWriter: r.make(),
    workspace: { files: async (options: Record<string, unknown>) => (asked.push(options), await answer()) },
    log: (event: Record<string, unknown>) => r.logs.push(event),
  } as unknown as Deps;
  const files = new RunFiles(() => d, async () => "f".repeat(40));
  const note = async (at?: string): Promise<void> => {
    if (at) Object.assign(run, { last_activity_at: at });
    files.note(run);
    await new Promise((done) => setTimeout(done, 5));
  };
  await note("1");
  assert.deepEqual(asked, [
    { repo: "o/web", slot: 2, base: "f".repeat(40), project: { name: "shop", dir: "web" }, near: ["src"] },
    { repo: "o/api", slot: 2, base: "f".repeat(40), project: { name: "shop", dir: "api" }, near: [] },
  ]);
  assert.deepEqual(r.records().map(({ kind, member }) => [kind, member]), [["files", "o/web"], ["files", "o/api"]]);
  await note();
  assert.equal(asked.length, 2, "nothing was done since");
  answer = async () => { throw new Error("no answer"); };
  await note("2");
  await note("3");
  assert.equal(r.logs.length, 1);
  answer = async () => ({ files: [], more: 0 });
  held = false;
  await note("4");
  assert.equal(r.records().length, 2, "a run that ended meanwhile gets no more lines");
  Object.assign(run, { phase: "delivering" });
  const before = asked.length;
  await note("5");
  assert.equal(asked.length, before);
});
