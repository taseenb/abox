// Memory's entry: its command check (checks.memory) and its data hooks (backup, restore), which abox's runner calls in
// the hooks' sandbox (the check's with its data folders read-only). Each runs Docker with a fresh DOCKER_CONFIG (/root
// is hidden in the sandbox); a refusal is one line, prefixed "hindsight:".
import type { Check, Hook } from "abox:ext";
import { spawnSync } from "node:child_process";
import { closeSync, openSync, renameSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import {
  type Io, Failure, api, checksum, container, database, docker, dockerOut, fail, hasImage, images, isDump, isReady,
  newestDump, pgvector, ready, running, sha256, sql, user, withIo,
} from "./pg.ts";

// check (sudo abox doctor): the pinned images present, the database ready with pgvector, one line each; the failures' count.
export function check(io: Io): number {
  let failed = 0;
  const line = (ok: boolean, what: string, detail: string) => {
    failed += ok ? 0 : 1;
    io.say(`${ok ? "ok  " : "FAIL"} ${what}: ${detail}`);
  };

  let pinned: Record<string, string> = {};
  try {
    pinned = images(io.env);
  } catch (e) {
    if (!(e instanceof Failure)) {
      throw e;
    }
    line(false, "images", e.message);
  }
  for (const [name, ref] of Object.entries(pinned)) {
    const present = hasImage(io, ref);
    line(present, `image ${name}`, present ? ref : `${ref} is not present. Run sudo abox config sync to pull it`);
  }

  const ready = isReady(io);
  line(ready, "database", ready ? "pg_isready" : "pg_isready failed");
  const version = ready ? pgvector(io) : "";
  line(version !== "", "pgvector", version !== "" ? `version ${version}` : ready ? "the extension is not installed" : "not checked because the database is not ready");
  return failed;
}

// Memory's backup hook: a checked pg_dump (custom format, safe while the API runs) as hindsight-YYYYmmdd-HHMMSS.dump
// with a sha256sum line; a stopped database leaves the folder empty.
export function backupTo(io: Io, dir: string | undefined): void {
  if (!dir) {
    fail("backup: no folder given");
  }
  if (!running(io)) {
    io.say(`${container} is not running: nothing to back up`);
    return;
  }
  if (!ready(io)) {
    fail(`${container} is running but not ready, so nothing was backed up`);
  }

  const stamp = new Date(io.now()).toISOString().replace(/[-:]/g, "").replace("T", "-").slice(0, 15);
  const out = `${dir}/hindsight-${stamp}.dump`;
  const partial = `${out}.partial`;
  const fd = openSync(partial, "wx", 0o600);
  const dump = spawnSync("docker", ["exec", container, "pg_dump", "-U", user, "-d", database, "-Fc"], {
    env: io.env,
    stdio: ["ignore", fd, "inherit"],
  });
  closeSync(fd);
  if (dump.status !== 0 || !isDump(partial)) {
    unlinkSync(partial);
    fail(dump.status !== 0 ? "pg_dump failed" : "pg_dump did not write a custom-format archive");
  }
  renameSync(partial, out);
  writeFileSync(`${out}.sha256`, `${sha256(out)}  hindsight-${stamp}.dump\n`, { mode: 0o600 });
  io.say(`backup ok: ${out} (${statSync(out).size} bytes)`);
}

// Memory's restore hook: the newest hindsight-*.dump, checked, restored into a database of its own, which then takes the
// place of Memory's: what a newer Hindsight added has no part in it, and a dump that fails leaves Memory as it was. The
// API's container is stopped meanwhile (it holds connections to the database that goes), then started and waited for
// until healthy. The sandbox has no systemd manager and no loopback, so it is all Docker's (abox stops the service around
// the hook, and its stop leaves the database up). healthWait: the API's time to be healthy again.
export const healthWait = 600_000;

export function restoreFrom(io: Io, dir: string | undefined, wait = healthWait): void {
  if (!dir) {
    fail("restore: no folder given");
  }
  const dump = newestDump(dir);
  if (dump === "") {
    fail(`no hindsight-*.dump in ${dir}`);
  }
  switch (checksum(dump)) {
    case "bad":
      fail(`the checksum of ${dump} does not match`);
    case "none":
      io.warn(`WARN: ${dump} has no checksum, so only its header is checked`);
  }
  if (!isDump(dump)) {
    fail(`${dump} is not a pg_dump custom-format archive`);
  }
  if (!running(io) || !ready(io)) {
    fail(`${container} is not running. Run sudo abox config sync to start Memory, then restore again`);
  }

  if (!docker(io, ["stop", "--time", "75", api]) && running(io, api)) {
    fail(`could not stop ${api}, so nothing was restored`);
  }
  const fd = openSync(dump, "r");
  const next = `${database}_next`;
  const last = `${database}_last`;
  const restored = sql(io, `DROP DATABASE IF EXISTS ${next}`, `CREATE DATABASE ${next}`) &&
    docker(io, ["exec", "-i", container, "pg_restore", "-U", user, "-d", next, "--exit-on-error", "--no-owner"],
      [fd, "ignore", "inherit"]) &&
    sql(io, `DROP DATABASE IF EXISTS ${last}`,
      `BEGIN; ALTER DATABASE ${database} RENAME TO ${last}; ALTER DATABASE ${next} RENAME TO ${database}; COMMIT`);
  closeSync(fd);
  sql(io, `DROP DATABASE IF EXISTS ${restored ? last : next}`);
  // the API comes back either way
  if (!docker(io, ["start", api])) {
    fail(`${api} did not start. Run docker logs ${api} to see why`);
  }
  if (!restored) {
    fail("the restore failed, so nothing was restored. Memory is as it was");
  }

  const deadline = io.now() + wait;
  let health = "";
  for (;;) {
    health = dockerOut(io, ["inspect", "--format", "{{.State.Health.Status}}", api]);
    if (health === "healthy") {
      io.say(`restored ${dump}`);
      return;
    }
    if (io.now() >= deadline) {
      break;
    }
    io.sleep(2000);
  }
  fail(`restored, but ${api} is not healthy after ${wait / 1000} s (${health || "no status"})`);
}

export const checks: Record<string, Check> = {
  memory: (ctx) => withIo(ctx.env, ctx.log, (io) => {
    const failed = check(io);
    return failed === 0 ? true : `hindsight: ${failed} of Memory's checks failed`;
  }),
};

export const backup: Hook = (ctx) => withIo(ctx.env, ctx.log, (io) => backupTo(io, ctx.args[0]));

export const restore: Hook = (ctx) => withIo(ctx.env, ctx.log, (io) => restoreFrom(io, ctx.args[0]));
