import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

import { readCapacity } from "../src/capacity.js";
import { parseConfig } from "../src/config.js";

// What agentd reads: cli/testdata/agentd-config-keys.json lists
// the keys of the deployed config parseConfig reads and those of capacity.json readCapacity reads. The CLI restarts
// agentd when these values change, and for nothing else of the two files (apply.AgentdKeys, which a Go test keeps
// equal to the file). A key read here and not listed there would leave agentd on its old value after an apply: the
// reads are watched through proxies, so such a key fails this test even when no document holds it.

const file = fileURLToPath(new URL("../../cli/testdata/agentd-config-keys.json", import.meta.url));
const listed = JSON.parse(readFileSync(file, "utf8")) as { config: string[]; capacity: string[] };
// HARNESS stands for the configuration's harness: this file's configuration's is opencode
const keys = { ...listed, config: listed.config.map((k) => k.replace("HARNESS", "opencode")) };

type Doc = Record<string, unknown>;

/** Every key agentd reads, given; with keys it does not read beside them. */
const config = (): Doc => ({
  schema_version: 4,
  admin_user: "admin",
  repos: [
    {
      slug: "o/r", base: "main", setup: ["npm ci"], test: ["npm test"], timeout_min: 60, enabled: true, max_parallel_runs: 1,
      settings: { hindsight: { bank: "o-r" } }, dev: "npm run dev", health: "localhost:3000", ports: { web: 3000 },
    },
  ],
  projects: [{ name: "shop", repos: ["o/r"], max_parallel_runs: 1, timeout_min: 60, people: [{ name: "Bob", ids: ["github:bob"] }] }],
  people: [{ name: "Alice", ids: ["github:alice"] }],
  bindings: [{ source: "chat", channel: "C1", repo: "o/r" }],
  mentions: { prefix: "/abox" },
  backup: { scheduled: true },
  providers: { p: { env: ["P_API_KEY"], settings: { baseURL: "https://p.example" }, models: { m: { name: "M" } } } },
  limits: {
    max_fix_loops: 2, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 1024,
    max_parallel_runs: "auto", max_builders_per_run: 1, stall_min: 10, stall_nudge: true, max_run_min: 0,
    max_sessions: 50,
  },
  extensions: { docker: {}, hindsight: { ports: { ui: 9999 } }, opencode: { models: { default: "p/m", small: "p/s", roles: { lead: "p/l" } } } },
});

/** capacity.json as the CLI writes it (box.Capacity). */
const capacity = (): Doc => ({
  machine: { cores: 16, mem_total_bytes: 34359738368, disk_free_bytes: 123456789, ext_mem_gib: 2 },
  profile: { run_cores: 2, run_mem_gib: 3, run_disk_gib: 10, reserve_cores: 2, reserve_mem_gib: 6 },
  terms: { cpu: 7, ram: 8, disk: 11 },
  computed: 7,
  limited_by: "cpu",
  override: 0,
  slots: 7,
  measured_at: "2026-11-21T00:00:00Z",
});

/** A key's path as the file writes it, in steps: NAME[] gives NAME then [] (each item), * each key. */
const steps = (key: string): string[] => key.split(".").flatMap((name) => (name.endsWith("[]") ? [name.slice(0, -2), "[]"] : [name]));
const written = (path: string[]): string => path.map((s, i) => (s === "[]" ? s : i === 0 ? s : `.${s}`)).join("");

/**
 * The paths read takes through the documents it wraps: each value behind a proxy that notes the key read, as [] for a
 * list's items (an index, its length, a method) and as * for the keys of an object it enumerated.
 */
function readsOf(read: (wrap: (doc: unknown) => unknown) => void): string[][] {
  const seen = new Map<string, string[]>();
  const wrap = (value: unknown, at: string[]): unknown => {
    if (value === null || typeof value !== "object") return value;
    const list = Array.isArray(value);
    let enumerated = false;
    const step = (key: string | symbol): string | null => (list ? "[]" : typeof key === "symbol" ? null : enumerated ? "*" : key);
    const note = (path: string[]): void => void seen.set(path.join("\u0000"), path);
    return new Proxy(value, {
      get(target, key, receiver) {
        const child: unknown = Reflect.get(target, key, receiver);
        const name = step(key);
        if (name === null) return child;
        note([...at, name]);
        return typeof child === "function" ? child : wrap(child, [...at, name]);
      },
      has(target, key) {
        const name = step(key);
        if (name !== null) note([...at, name]);
        return Reflect.has(target, key);
      },
      ownKeys(target) {
        enumerated = true;
        if (!list) note([...at, "*"]);
        return Reflect.ownKeys(target);
      },
    });
  };
  read((doc) => wrap(doc, []));
  return [...seen.values()];
}

const within = (a: string[], b: string[]): boolean => a.length <= b.length && a.every((s, i) => s === b[i]);

/** The reads no listed key accounts for (neither on its way nor inside its value), and the listed keys never read. */
function compare(reads: string[][], listed: string[]): { unlisted: string[]; unread: string[] } {
  const paths = listed.map(steps);
  return {
    unlisted: reads.filter((r) => !paths.some((p) => within(r, p) || within(p, r))).map(written).sort(),
    unread: listed.filter((key) => !reads.some((r) => r.join("\u0000") === steps(key).join("\u0000"))),
  };
}

function configReads(doc: Doc): string[][] {
  return readsOf((wrap) => {
    parseConfig(wrap(doc));
  });
}

function capacityReads(doc: Doc): string[][] {
  const dir = mkdtempSync(join(tmpdir(), "abox-agentd-keys-"));
  try {
    const path = join(dir, "capacity.json");
    writeFileSync(path, JSON.stringify(doc));
    return readsOf((wrap) => {
      const parse = JSON.parse;
      JSON.parse = ((text: string, reviver?: Parameters<typeof JSON.parse>[1]) => wrap(parse(text, reviver))) as typeof JSON.parse;
      try {
        assert.equal(readCapacity(path).problem, undefined);
      } finally {
        JSON.parse = parse;
      }
    });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("parseConfig reads the listed keys of the config, and no other", () => {
  assert.deepEqual(compare(configReads(config()), keys.config), { unlisted: [], unread: [] });
});

test("readCapacity reads the listed keys of capacity.json, and no other", () => {
  assert.deepEqual(compare(capacityReads(capacity()), keys.capacity), { unlisted: [], unread: [] });
});

test("the watch sees a key read and not listed, and a listed key not read", () => {
  const reads = configReads(config());
  assert.deepEqual(compare(reads, keys.config.filter((k) => k !== "limits.trail_max_mb")).unlisted, ["limits.trail_max_mb"]);
  assert.deepEqual(compare(reads, [...keys.config, "limits.x"]).unread, ["limits.x"]);
  const probe = readsOf((wrap) => {
    const doc = wrap({ a: { b: 1 }, list: [{ c: 2 }], map: { k: { d: 3 } } }) as { a: Doc; list: Doc[]; map: Doc };
    void doc.a.missing;
    void doc.list.map((item) => item.c);
    void Object.values(doc.map).map((v) => (v as Doc).d);
  });
  assert.deepEqual(probe.map(written).sort(), ["a", "a.missing", "list", "list[]", "list[].c", "map", "map.*", "map.*.d"]);
});

// Set a key's value in a document: [] is the first item, * the first key.
function set(doc: Doc, key: string, value: unknown): Doc {
  const path = steps(key);
  let at = doc as Record<string, unknown>;
  for (const s of path.slice(0, -1)) {
    const next = s === "[]" ? (at as unknown as unknown[])[0] : s === "*" ? at[Object.keys(at)[0] ?? ""] : at[s];
    at = next as Record<string, unknown>;
  }
  at[path[path.length - 1] ?? ""] = value;
  return doc;
}

const parsed = (doc: Doc): string => {
  try {
    return JSON.stringify(parseConfig(doc));
  } catch (error) {
    return `refused: ${(error as Error).message}`;
  }
};

function capacityRead(doc: Doc): string {
  const dir = mkdtempSync(join(tmpdir(), "abox-agentd-keys-"));
  try {
    writeFileSync(join(dir, "capacity.json"), JSON.stringify(doc));
    return JSON.stringify(readCapacity(join(dir, "capacity.json")));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("each listed key changes what agentd runs with; another key does not", () => {
  const other: Record<string, unknown> = {
    schema_version: 5, "repos[].slug": "o/other", "repos[].base": "dev", "repos[].setup": ["make"], "repos[].test": ["make test"],
    "repos[].timeout_min": 30, "repos[].enabled": false, "repos[].max_parallel_runs": 2, "repos[].harness": "opencode",
    "repos[].new_thread_hint": false, "repos[].handoff_tokens": 100_000,
    "repos[].plan_first": true, "repos[].plan_folder": "docs/plans", "repos[].keep_plan": false, "projects[].plan_first": true,
    "limits.max_question_rounds": 2,
    "projects[].name": "store", "projects[].repos": ["o/other"], "projects[].max_parallel_runs": 2, "projects[].timeout_min": 90,
    "projects[].harness": "opencode", "projects[].handoff_tokens": 200_000, "projects[].people": [{ name: "Carol", ids: ["github:carol"] }],
    people: [{ name: "Dan", ids: ["github:dan"] }],
    bindings: [{ source: "chat", channel: "C2", project: "shop" }],
    "limits.max_fix_loops": 3,
    "limits.max_cost_per_run_usd": 3, "limits.max_cost_per_day_usd": 20, "limits.trail_retention_days": 7,
    "limits.trail_max_mb": 512, "limits.max_parallel_runs": 3, "limits.max_builders_per_run": 2,
    "limits.stall_min": 5, "limits.stall_nudge": false, "limits.max_run_min": 60, "limits.max_sessions": 10,
    "mentions.prefix": "/bot",
    "extensions.opencode.models": { default: "p/n", small: "p/t", roles: { lead: "p/x" } },
    "providers.*.env": ["Q_KEY"],
  };
  assert.deepEqual(Object.keys(other).sort(), [...keys.config].sort(), "a changed value for each listed key");
  const base = parsed(config());
  for (const [key, value] of Object.entries(other)) {
    assert.notEqual(parsed(set(config(), key, value)), base, key);
  }
  for (const [what, doc] of Object.entries({
    "a key at the top": { ...config(), x: 1 },
    "an extension's option": set(config(), "extensions.hindsight.ports.ui", 9998),
    "an extension more": set(config(), "extensions.mise", {}),
    "a repository's settings": set(config(), "repos[].settings", { hindsight: { bank: "other" } }),
    "a repository's dev server": set(config(), "repos[].dev", "make dev"),
    "a repository's other key": set(config(), "repos[].x", 1),
    "a project's other key": set(config(), "projects[].x", 1),
    "the admin": set(config(), "admin_user", "root"),
    "the backup": set(config(), "backup.scheduled", false),
    "a provider's settings": set(config(), "providers.*.settings", { baseURL: "https://q.example" }),
    "a provider's models": set(config(), "providers.*.models", {}),
    "a provider without env": set(config(), "providers.q", { settings: {} }),
    "another option of the harness": set(config(), "extensions.opencode.x", 1),
    "a limit agentd does not have": set(config(), "limits.x", 1),
  })) {
    assert.equal(parsed(doc), base, what);
  }

  const slots = capacityRead(capacity());
  const otherCapacity: Record<string, unknown> = { slots: 3, computed: 8, limited_by: "ram", override: 3 };
  assert.deepEqual(Object.keys(otherCapacity).sort(), [...keys.capacity].sort(), "a changed value for each listed key");
  for (const [key, value] of Object.entries(otherCapacity)) {
    assert.notEqual(capacityRead(set(capacity(), key, value)), slots, key);
  }
  for (const [what, doc] of Object.entries({
    "the moment": set(capacity(), "measured_at", "2026-11-22T00:00:00Z"),
    "the extensions' memory": set(capacity(), "machine.ext_mem_gib", 4),
    "the free disk": set(capacity(), "machine.disk_free_bytes", 1),
    "the terms": set(capacity(), "terms", { cpu: 6, ram: 8, disk: 11 }),
    "the profile": set(capacity(), "profile.reserve_mem_gib", 8),
    "a key more": { ...capacity(), x: 1 },
  })) {
    assert.equal(capacityRead(doc), slots, what);
  }
});
