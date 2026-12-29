// The opencode extension's data hooks: OpenCode's databases in the agents' home (the runs' and
// the ask's), backed up online and restored over the current ones, which are kept.
import "./isolate-host.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { DatabaseSync } from "node:sqlite";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { backup, restore } from "../main.ts";
import { DB_REL } from "../data.ts";

function box(t: { after: (fn: () => void) => void }) {
  const root = mkdtempSync(join(tmpdir(), "abox-oc-data."));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const home = join(root, "home");
  const env = { ABOX_AGENTS_HOME: home };
  const dump = join(root, "dump");
  mkdirSync(dump);
  return { root, home, env, dump, db: join(home, DB_REL), ask: join(home, DB_REL, "..", "ask.db") };
}

function seed(path: string, value: string): void {
  mkdirSync(join(path, ".."), { recursive: true });
  const db = new DatabaseSync(path);
  db.exec("PRAGMA journal_mode=WAL; CREATE TABLE IF NOT EXISTS s (v TEXT); DELETE FROM s;");
  db.prepare("INSERT INTO s VALUES (?)").run(value);
  db.close();
}

const read = (path: string): string => {
  const db = new DatabaseSync(path, { readOnly: true });
  try {
    return String((db.prepare("SELECT v FROM s").get() as { v: string }).v);
  } finally {
    db.close();
  }
};

const ctx = (env: Record<string, string>, dir: string, lines: string[]) =>
  ({ args: [dir], env, options: {}, box: {}, log: (l: string) => void lines.push(l) });

test("backup copies the live database into the folder; restore puts it back and keeps the one it replaced", async (t) => {
  const b = box(t);
  seed(b.db, "first");
  const lines: string[] = [];
  await backup(ctx(b.env, b.dump, lines));
  assert.deepEqual(readdirSync(b.dump), ["opencode.db"]);
  assert.equal(read(join(b.dump, "opencode.db")), "first");

  seed(b.db, "second");
  restore(ctx(b.env, b.dump, lines));
  assert.equal(read(b.db), "first");
  assert.equal(read(`${b.db}.before-restore`), "second");
  restore(ctx(b.env, b.dump, lines));
  const kept = readdirSync(join(b.db, "..")).filter((f) => /^opencode\.db\.before-restore\.\d{8}T\d{6}Z$/.test(f));
  assert.equal(kept.length, 1, "a second restore keeps the first's database under a stamp");
});

test("no database: the backup leaves the folder empty, the restore of an empty folder changes nothing", async (t) => {
  const b = box(t);
  const lines: string[] = [];
  await backup(ctx(b.env, b.dump, lines));
  assert.deepEqual(readdirSync(b.dump), []);
  restore(ctx(b.env, b.dump, lines));
  assert.equal(existsSync(b.db), false);
});

test("a restore into a box with no database yet makes its folder", (t) => {
  const b = box(t);
  seed(join(b.root, "src.db"), "only");
  const src = join(b.root, "only");
  mkdirSync(src);
  const db = new DatabaseSync(join(b.root, "src.db"));
  db.exec(`VACUUM INTO '${join(src, "opencode.db")}'`);
  db.close();
  restore(ctx(b.env, src, []));
  assert.equal(read(b.db), "only");
});

test("a folder that cannot be read fails the backup: it is not nothing to back up", { skip: process.getuid?.() === 0 }, async (t) => {
  const b = box(t);
  seed(b.db, "first");
  chmodSync(join(b.db, ".."), 0o000);
  try {
    await assert.rejects(async () => backup(ctx(b.env, b.dump, [])), /EACCES/);
  } finally {
    chmodSync(join(b.db, ".."), 0o700);
  }
});

test("a backup of a database in use holds what was committed", async (t) => {
  const b = box(t);
  seed(b.db, "first");
  const live = new DatabaseSync(b.db);
  t.after(() => live.close());
  live.exec("UPDATE s SET v = 'live'");
  await backup(ctx(b.env, b.dump, []));
  assert.deepEqual(readdirSync(b.dump), ["opencode.db"]);
  assert.equal(read(join(b.dump, "opencode.db")), "live");
});

test("the ask's database goes with the main one: both are backed up while in use, both come back, each replaced one is kept", async (t) => {
  const b = box(t);
  seed(b.db, "runs");
  seed(b.ask, "asks");
  seed(join(b.ask, "..", "other.db"), "left out");
  const live = new DatabaseSync(b.ask);
  live.exec("UPDATE s SET v = 'asks, live'");
  const lines: string[] = [];
  await backup(ctx(b.env, b.dump, lines));
  live.close();
  assert.deepEqual(readdirSync(b.dump).sort(), ["ask.db", "opencode.db"]);

  seed(b.db, "later runs");
  seed(b.ask, "later asks");
  restore(ctx(b.env, b.dump, lines));
  assert.deepEqual([read(b.db), read(b.ask)], ["runs", "asks, live"]);
  assert.deepEqual([read(`${b.db}.before-restore`), read(`${b.ask}.before-restore`)], ["later runs", "later asks"]);
});

test("a backup without the ask's database leaves the box's in place", async (t) => {
  const b = box(t);
  seed(b.db, "runs");
  await backup(ctx(b.env, b.dump, []));
  assert.deepEqual(readdirSync(b.dump), ["opencode.db"]);
  seed(b.ask, "asks");
  restore(ctx(b.env, b.dump, []));
  assert.equal(read(b.ask), "asks");
  assert.equal(existsSync(`${b.ask}.before-restore`), false);
});

test("a box with only the ask's database backs it up and gets it back", async (t) => {
  const b = box(t);
  seed(b.ask, "asks");
  await backup(ctx(b.env, b.dump, []));
  assert.deepEqual(readdirSync(b.dump), ["ask.db"]);
  rmSync(b.ask);
  restore(ctx(b.env, b.dump, []));
  assert.equal(read(b.ask), "asks");
  assert.equal(existsSync(b.db), false);
});

/** Two ways a database is damaged: no database at all, and one with a page overwritten (it opens). */
const DAMAGES: Array<[string, (path: string) => void]> = [
  ["no database", (path) => writeFileSync(path, "not a database ".repeat(500))],
  ["a bad page", (path) => {
    rmSync(path, { force: true });
    const db = new DatabaseSync(path);
    db.exec("CREATE TABLE s (v TEXT)");
    for (let i = 0; i < 500; i++) db.exec("INSERT INTO s VALUES (hex(randomblob(50)))");
    db.close();
    const bytes = readFileSync(path);
    bytes.fill(7, 4096 * 3, 4096 * 5);
    writeFileSync(path, bytes);
  }],
];

for (const [what, damage] of DAMAGES) {
  test(`a damaged ask.db (${what}): the backup warns, leaves it out and holds the main one`, async (t) => {
    const b = box(t);
    seed(b.db, "runs");
    damage(b.ask);
    const lines: string[] = [];
    await backup(ctx(b.env, b.dump, lines));
    assert.deepEqual(readdirSync(b.dump), ["opencode.db"], "nothing of it, no -wal or -shm");
    assert.equal(read(join(b.dump, "opencode.db")), "runs");
    assert.match(lines.at(-1) ?? "", /^warning: .*ask\.db is damaged, so the backup leaves it out: ./);
    assert.ok(existsSync(b.ask), "the box's file is left");
  });

  test(`a damaged ask.db in the backup (${what}) is not restored: the box's stays, the main one is replaced`, async (t) => {
    const b = box(t);
    seed(b.db, "first");
    await backup(ctx(b.env, b.dump, []));
    damage(join(b.dump, "ask.db"));
    seed(b.db, "second");
    seed(b.ask, "asks");
    const lines: string[] = [];
    restore(ctx(b.env, b.dump, lines));
    assert.deepEqual([read(b.db), read(b.ask), existsSync(`${b.ask}.before-restore`)], ["first", "asks", false]);
    assert.ok(lines.some((line) => /^warning: the backup's ask\.db is damaged, so it is not restored/.test(line)), lines.join("\n"));
  });
}

test("a damaged opencode.db fails the backup", async (t) => {
  const b = box(t);
  seed(b.ask, "asks");
  writeFileSync(b.db, "not a database ".repeat(500));
  await assert.rejects(async () => backup(ctx(b.env, b.dump, [])), /file is not a database/);
});
