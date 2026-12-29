#!/usr/bin/env tsx
import { cpSync, existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { parseArgs } from "node:util";

import { startFakeAdmin } from "./fake-admin.js";
import { startFakeGitHub } from "./fake-github.js";
import { fakeSettings } from "./fake-settings.js";
import { mintGrant } from "./mint-grant.js";
import { follow, seed, type SeedSummary } from "./seed-state.js";
import { RUNNER, spawnWebd, webdEnv } from "./webd-env.js";

/**
 * Development only: the real web server, unchanged, on a seeded state directory (`web/.dev`). No switch skips the
 * login: the link it prints is the way in; `npm run web:mint` prints a new one after five minutes. The extensions'
 * pages are placed as the engine places them (`pages/ID` and the summary's `page`): every first-party extension's
 * `web/`, and the fixture's own page (`dev/page`). The GitHub App's hand-off goes to a stand-in for github.com on the
 * next port.
 */

const { values } = parseArgs({
  options: {
    dir: { type: "string" },
    origin: { type: "string" },
    port: { type: "string" },
    static: { type: "string" },
    reseed: { type: "boolean" },
    follow: { type: "boolean" },
  },
});

const repo = resolve(RUNNER, "..");
const dir = resolve(values.dir ?? join(repo, "web", ".dev"));
const origin = values.origin ?? "http://localhost:5173";
const port = values.port ?? "49381";
const staticDir = resolve(values.static ?? join(repo, "web", "dist"));

let summary: SeedSummary | null = null;
if (values.reseed || !existsSync(join(dir, "state", "runs.jsonl"))) {
  summary = await seed({ dir, now: Math.floor(Date.now() / 60_000) * 60_000 });
  process.stdout.write(`seeded ${summary.runs} runs in ${dir}\n`);
}

/** Placed again on every start, so an edited page shows after a restart. */
function placePages(): void {
  const pages = join(dir, "pages");
  rmSync(pages, { recursive: true, force: true });
  const entries: Record<string, { version: string; options: Record<string, never>; page: { title: string; ops: string[] } }> = {};
  const place = (id: string, from: string, title: string, ops: string[], version: string) => {
    mkdirSync(pages, { recursive: true });
    cpSync(from, join(pages, id), { recursive: true });
    entries[id] = { version, options: {}, page: { title, ops } };
  };
  const extensions = join(repo, "extensions");
  for (const id of readdirSync(extensions).sort()) {
    if (!existsSync(join(extensions, id, "web", "index.html"))) continue;
    const manifest = JSON.parse(readFileSync(join(extensions, id, "extension.json"), "utf8")) as { name?: string; version?: string; web?: { ops?: string[] } };
    place(id, join(extensions, id, "web"), manifest.name ?? id, manifest.web?.ops ?? [], manifest.version ?? "0.0.0");
  }
  place("fixture", join(RUNNER, "dev", "page"), "Fixture page", ["auth.status", "auth.test"], "1.0.0");
  writeFileSync(join(dir, "extensions.json"), `${JSON.stringify({ extensions: entries, memory: false }, null, 2)}\n`);
}
placePages();

const grant = mintGrant(join(dir, "grants"));
process.stdout.write(`\nlog in (5 minutes, one use):\n  ${origin}/#grant=${grant.token}\n\n`);

const adminSocket = join(dir, "admin.sock");
const githubPort = Number(port) + 1;
const settings = fakeSettings({ github: `http://127.0.0.1:${githubPort}` });
const github = startFakeGitHub(githubPort, origin, () => settings.handoffState());
const admin = startFakeAdmin(adminSocket, join(dir, "PAUSED"), { settings });
const child = spawnWebd(webdEnv(dir, { port, staticDir, env: { ...process.env, ABOX_ADMIN_SOCKET: adminSocket } }), { stdio: "inherit" });
const stop = values.follow && summary?.running ? follow(join(dir, "state"), summary.running) : null;
if (values.follow && !summary?.running) process.stderr.write("--follow needs a fresh seed (--reseed): the running run lives in the process that seeded it\n");
for (const signal of ["SIGINT", "SIGTERM"] as const) process.on(signal, () => child.kill(signal));
child.on("exit", (code) => {
  stop?.();
  admin.close();
  github.close();
  process.exit(code ?? 0);
});
