/** The daemon's structural rules, read from the source text; a failure names the file and the line. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, isAbsolute, join, relative, resolve } from "node:path";

import { LEDGER_STAGES } from "../src/contracts.js";

const SRC = join(import.meta.dirname, "..", "src");

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return sources(path);
    return entry.name.endsWith(".ts") ? [path] : [];
  });
}

const FILES = sources(SRC).map((path) => ({ name: relative(SRC, path), text: readFileSync(path, "utf8") }));
const inDaemon = (name: string): boolean => name.startsWith("daemon/");
const lineOf = (text: string, index: number): number => text.slice(0, index).split("\n").length;

interface Edge {
  from: string;
  to: string;
  typeOnly: boolean;
  line: number;
}

const EDGES: Edge[] = FILES.flatMap(({ name, text }) =>
  [...text.matchAll(/^import\s+(type\s+)?(?:([^;]*?)\s+from\s+)?"(\.[^"]+)";/gm)].map((m) => {
    const specifiers = (m[2] ?? "").replace(/[{}]/g, "").split(",").map((part) => part.trim()).filter(Boolean);
    const typeOnly = Boolean(m[1]) || (specifiers.length > 0 && specifiers.every((part) => part.startsWith("type ")));
    const to = relative(SRC, resolve(SRC, dirname(name), (m[3] as string).replace(/\.js$/, ".ts")));
    return { from: name, to, typeOnly, line: lineOf(text, m.index ?? 0) };
  }),
);

test("imports point one way: only agentd.ts (agentd-env.ts its types) and daemon/ import daemon/, nothing imports agentd.ts", () => {
  const composes = (edge: Edge): boolean => edge.from === "agentd.ts" || (edge.from === "agentd-env.ts" && edge.typeOnly);
  const wrong = EDGES.filter(
    (edge) => (inDaemon(edge.to) && !composes(edge) && !inDaemon(edge.from)) || edge.to === "agentd.ts",
  ).map((edge) => `${edge.from}:${edge.line} imports ${edge.to}`);
  assert.deepEqual(wrong, []);
});

test("run/ imports nothing of daemon/, observe/, web/ or agentd.ts", () => {
  const wrong = EDGES.filter(
    (edge) => edge.from.startsWith("run/") && (/^(daemon|observe|web)\//.test(edge.to) || edge.to === "agentd.ts"),
  ).map((edge) => `${edge.from}:${edge.line} imports ${edge.to}`);
  assert.deepEqual(wrong, []);
});

test("no top-level src/*.ts shares a basename with a file of daemon/, observe/ or run/", () => {
  const top = new Set(FILES.filter(({ name }) => !name.includes("/")).map(({ name }) => name));
  const repeated = FILES.filter(({ name }) => /^(daemon|observe|run)\/[^/]+$/.test(name) && top.has(name.split("/")[1] as string))
    .map(({ name }) => `${name} repeats src/${name.split("/")[1]}`);
  assert.deepEqual(repeated, []);
});

test("agentd.ts is the daemon's one composition root: daemon/ constructs none of its collaborators", () => {
  const found = FILES.filter(({ name }) => inDaemon(name)).flatMap(({ name, text }) =>
    [...text.matchAll(/new GitHub\(|new Git\(|makeClient\(|new Ledger\(|new TrailWriter\(|new WorkspaceClient\(/g)].map(
      (m) => `${name}:${lineOf(text, m.index ?? 0)} ${m[0]}`,
    ),
  );
  assert.deepEqual(found, []);
});

test("no runtime import cycle inside daemon/", () => {
  const graph = new Map<string, string[]>();
  for (const edge of EDGES) {
    if (edge.typeOnly || !inDaemon(edge.from) || !inDaemon(edge.to)) continue;
    graph.set(edge.from, [...(graph.get(edge.from) ?? []), edge.to]);
  }
  const done = new Set<string>();
  const cycles: string[] = [];
  const visit = (node: string, path: string[]): void => {
    if (path.includes(node)) {
      cycles.push([...path.slice(path.indexOf(node)), node].join(" -> "));
      return;
    }
    if (done.has(node)) return;
    for (const next of graph.get(node) ?? []) visit(next, [...path, node]);
    done.add(node);
  };
  for (const node of graph.keys()) visit(node, []);
  assert.deepEqual(cycles, []);
});

/**
 * The import rule: an extension's code is its own, served from its own process (agentd reaches
 * GitHub and its harness on their sockets in /run/abox-svc, contracts-http.ts), so nothing under runner/src or web/src
 * imports from extensions/, and a file under extensions/ID/ imports only its own folder, node's own modules and the
 * types of abox:ext (the box runs no npm for an extension). The registry's files it uses are its kit, a byte copy in
 * extensions/ID/contracts/ (scripts/dev/kit.mjs writes it; the test below holds it equal). The rule
 * has no exception: a package the extension runs is its packages.npm pin, loaded by its absolute path on the box
 * (OpenCode's client, Claude Code's SDK).
 */
const EXTENSIONS = join(import.meta.dirname, "..", "..", "extensions");
// a harness's library in runner/node_modules (OpenCode's client, Claude Code's SDK): e2e:contracts reaches none
const HARNESS_LIBRARY = /^@opencode\/|^@anthropic-ai\//;
const GITHUB_EXTENSION = join(EXTENSIONS, "github");
const CONTRACTS = join(import.meta.dirname, "..", "..", "contracts");
const WEB_SRC = join(import.meta.dirname, "..", "..", "web", "src");
// every module specifier: import, export … from, import(), a type's import("…")
const SPECIFIER = /(?:\bfrom\s*|\bimport\s*\(\s*|^\s*import\s+)"([^"]+)"/gm;
const isInside = (dir: string, path: string): boolean => {
  const rel = relative(dir, path);
  return rel !== "" && !rel.startsWith("..") && !isAbsolute(rel);
};
function sourcesOf(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return entry.name === "node_modules" ? [] : sourcesOf(path);
    return /\.(ts|tsx|js|mjs)$/.test(entry.name) ? [path] : [];
  });
}

test("runner/src and web/src import nothing from extensions/: agentd reaches GitHub and its harness on their sockets", () => {
  const importers: string[] = [];
  for (const [base, label] of [[SRC, "runner/src"], [WEB_SRC, "web/src"]] as const) {
    const files = sourcesOf(base);
    assert.ok(files.length > 0, `${label}'s sources are found`);
    for (const path of files) {
      const text = readFileSync(path, "utf8");
      for (const m of text.matchAll(SPECIFIER)) {
        const specifier = m[1] as string;
        if (specifier.startsWith(".") && isInside(EXTENSIONS, resolve(dirname(path), specifier))) {
          importers.push(`${label}/${relative(base, path)}:${lineOf(text, m.index ?? 0)} imports ${specifier}`);
        }
      }
    }
  }
  assert.deepEqual(importers, []);
  // the rule reads what it should: a specifier into the extension resolves inside it
  assert.ok(isInside(EXTENSIONS, resolve(SRC, "../../extensions/github/src/server.ts")));
});

test("an extension imports only its own folder (its kit in ./contracts/), node's own modules and abox:ext's types", () => {
  const ids = readdirSync(EXTENSIONS, { withFileTypes: true }).filter((entry) => entry.isDirectory()).map((entry) => entry.name);
  assert.ok(sourcesOf(GITHUB_EXTENSION).some((path) => path.endsWith(join("src", "events", "source.ts"))), "the extensions' sources are found");
  const wrong: string[] = [];
  for (const id of ids) {
    const extension = join(EXTENSIONS, id);
    for (const path of sourcesOf(extension)) {
      const text = readFileSync(path, "utf8");
      for (const m of text.matchAll(SPECIFIER)) {
        const specifier = m[1] as string;
        const at = `extensions/${id}/${relative(extension, path)}:${lineOf(text, m.index ?? 0)} imports ${specifier}`;
        if (!specifier.startsWith(".")) {
          // abox:ext is the entry's types, an \`import type\` Node erases
          const erased = specifier === "abox:ext" && /^import type\b/.test(text.slice(text.lastIndexOf("\n", m.index ?? 0) + 1));
          // an extension's test/ never ships: its page test runs on the web's vitest and testing library
          const testPackage = isInside(join(extension, "test"), path) && (specifier === "vitest" || specifier.startsWith("@testing-library/"));
          if (!specifier.startsWith("node:") && !erased && !testPackage) wrong.push(`${at}: a package (the box runs no npm for it)`);
          continue;
        }
        const target = resolve(dirname(path), specifier);
        // its test/ never ships: it may take a contract's fake from the registry, and run its page on the page kit's stub
        const inTest = isInside(join(extension, "test"), path);
        if (inTest && (isInside(CONTRACTS, target) || target === join(EXTENSIONS, "..", "web", "kit", "stub.js"))) continue;
        if (isInside(join(SRC, ".."), target)) wrong.push(`${at}: the runner's`);
        else if (!isInside(extension, target)) wrong.push(`${at}: outside the extension (the registry's files are its kit, ./contracts/: node scripts/dev/kit.mjs)`);
        else if (!specifier.endsWith(".ts") && !specifier.endsWith(".json")) wrong.push(`${at}: not a .ts or .json specifier (the box's Node runs it as it is)`);
        // a shipped file's import ships too: the author's tooling stays in the repository (ext.AuthorTooling)
        else if (!authorTooling(relative(extension, path)) && authorTooling(relative(extension, target))) {
          wrong.push(`${at}: the author's tooling, which never ships to the box (test/, contracts/*/fake.ts and check.ts)`);
        }
      }
    }
  }
  assert.deepEqual(wrong, []);
});

// ext.AuthorTooling (cli/internal/ext/tooling.go): a tree's files the box never gets
const authorTooling = (rel: string): boolean => {
  const name = rel.split("\\").join("/");
  return ["extension.schema.json", "abox-ext.d.ts", "tsconfig.json"].includes(name) || name.startsWith("test/") ||
    /^contracts\/[^/]+\/(fake|check)\.ts$/.test(name);
};

test("no runner/test/ext-* file: an extension's tests live in extensions/ID/test/, the core's are named for their core subject", () => {
  const left = readdirSync(import.meta.dirname).filter((name) => name.startsWith("ext-"));
  assert.deepEqual(left, [], `move each to extensions/ID/test/ (it imports its tree, its kit, node: and the test packages), or name it for the core code it tests`);
});

/**
 * The core tests that import extensions/. The core is tested on the contracts' fakes, so the list only shrinks: a new
 * file importing an extension fails, and a file that imports none asks to come off the list, its count with it.
 * Those on GitHub's code pair it with the core's on purpose: this rule, text-copies (the extension's copies of the core's helpers), extmain-ops and
 * github-token-source (its ops and tokens run by the core's op entry and git), and the e2e family (the product over
 * GitHub's served code and a fake GitHub API). So do those on OpenCode's: configcheck-session (the core's checkConfig on OpenCode's session file),
 * repoenv-plugin and run-model-override (OpenCode's plugin as config sync renders it, the run's override through it),
 * harness-client-opencode (agentd's client over OpenCode's service), opencode-bounds (OpenCode's client calls bounded by
 * agentd's watchdog), and e2e-harness (the product over OpenCode's served harness).
 */
const CORE_TESTS_ON_EXTENSIONS = [
  "architecture.test.ts", "configcheck-session.test.ts", "e2e-app.test.ts", "e2e-harness.ts",
  "extmain-ops.test.ts", "github-token-source.test.ts", "harness-client-opencode.test.ts",
  "opencode-bounds.test.ts", "repoenv-plugin.test.ts", "run-model-override.test.ts", "text-copies.test.ts",
];
const CORE_TESTS_ON_EXTENSIONS_COUNT = 11;

test("the core tests that import extensions/ are a counted list that only shrinks", () => {
  // any quote and a template's head: `../../extensions/${id}/…` resolves inside extensions/ too
  const anySpecifier = /(?:\bfrom\s*|\bimport\s*\(\s*|^\s*import\s+)["'`]([^"'`]+)["'`]/gm;
  const found = sourcesOf(import.meta.dirname).flatMap((path) => {
    const text = readFileSync(path, "utf8");
    const imports = [...text.matchAll(anySpecifier)].some(
      (m) => (m[1] as string).startsWith(".") && isInside(EXTENSIONS, resolve(dirname(path), m[1] as string)),
    );
    return imports ? [relative(import.meta.dirname, path).split("\\").join("/")] : [];
  });
  assert.ok(found.includes("architecture.test.ts"), "the rule reads its own imports");
  const problems = [
    ...found.filter((name) => !CORE_TESTS_ON_EXTENSIONS.includes(name)).map((name) =>
      `runner/test/${name} imports extensions/: an extension's test goes in extensions/ID/test/, a core test runs on the contracts' fakes (contracts/NAME@MAJOR/fake.ts)`),
    ...CORE_TESTS_ON_EXTENSIONS.filter((name) => !found.includes(name)).map((name) =>
      `runner/test/${name} imports no extension now: take it off CORE_TESTS_ON_EXTENSIONS and lower the count (the list only shrinks)`),
  ];
  assert.deepEqual(problems, []);
  assert.equal(CORE_TESTS_ON_EXTENSIONS.length, CORE_TESTS_ON_EXTENSIONS_COUNT, "the list only shrinks: its count goes down with it, never up");
});

test("runner/package.json's dependencies hold no harness's library, and boundary.allow has no runner/package.json line", () => {
  const ROOT = join(import.meta.dirname, "..", "..");
  const pkg = JSON.parse(readFileSync(join(ROOT, "runner", "package.json"), "utf8")) as { dependencies?: Record<string, string> };
  const libraries = Object.keys(pkg.dependencies ?? {}).filter((name) => HARNESS_LIBRARY.test(name));
  assert.deepEqual(libraries, [], "a harness's library is its extension's packages.npm pin, loaded by its absolute path on the box");
  const allow = readFileSync(join(ROOT, "cli", "internal", "layers", "boundary.allow"), "utf8").split("\n");
  const lines = allow.flatMap((line, i) => (/^\s*#/.test(line) || !/\brunner\/package\.json\b/.test(line) ? [] : [`boundary.allow:${i + 1}: ${line}`]));
  assert.deepEqual(lines, [], "the runner names no extension's package: take the line out of cli/internal/layers/boundary.allow");
});

function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? filesUnder(join(dir, entry.name)) : [join(dir, entry.name)],
  );
}

// the kit: each file under extensions/ID/contracts/ is a byte copy of the registry's own, so a tree
// carries the contract it imports and a change under contracts/ reaches every copy
test("each extension's contract kit (extensions/ID/contracts/) is a byte copy of the registry's contracts/", () => {
  const kits = readdirSync(EXTENSIONS, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => join(EXTENSIONS, entry.name, "contracts"))
    .filter((kit) => readdirSync(dirname(kit)).includes("contracts"));
  assert.deepEqual(kits.map((kit) => relative(EXTENSIONS, dirname(kit))).sort(), ["claude-code", "github", "opencode"]);
  const drift: string[] = [];
  for (const kit of kits) {
    for (const copy of filesUnder(kit)) {
      const source = join(CONTRACTS, relative(kit, copy));
      let want: string | undefined;
      try {
        want = readFileSync(source, "utf8");
      } catch {
        want = undefined;
      }
      if (readFileSync(copy, "utf8") !== want) drift.push(`extensions/${relative(EXTENSIONS, copy)}`);
    }
  }
  assert.deepEqual(drift, [], `${drift.join(", ")} differs from its source under contracts/. Run: node scripts/dev/kit.mjs`);
});

// abox's MCP server's kit: its folder alone is placed in the agents' home, so it carries the handoff's check
test("abox's MCP server's kit (runner/src/mcp/contracts/) is a byte copy of the registry's contracts/", () => {
  const kit = join(SRC, "mcp", "contracts");
  const copies = filesUnder(kit).map((copy) => relative(kit, copy)).sort();
  assert.deepEqual(copies, ["agent-harness@1/handoff.ts"]);
  const drift = copies.filter((file) => readFileSync(join(kit, file), "utf8") !== readFileSync(join(CONTRACTS, file), "utf8"));
  assert.deepEqual(drift, [], `${drift.join(", ")} differs from its source under contracts/. Run: node scripts/dev/kit.mjs`);
});

// git.ts is the core's git: the repo host's remote and credential through contracts.ts, never GitHub's
// code; the workspace helper runs as the agents' account and must never load it either
test("git.ts and workspaced.ts import nothing of GitHub's, nor does what they load, and name no host", () => {
  const reached = new Set<string>();
  const visit = (name: string): void => {
    if (reached.has(name)) return;
    reached.add(name);
    for (const edge of EDGES) if (edge.from === name && !edge.typeOnly) visit(edge.to);
  };
  visit("git.ts");
  visit("workspaced.ts");
  const github = [...reached].filter((name) => isInside(GITHUB_EXTENSION, resolve(SRC, name)));
  assert.deepEqual(github, []);
  // the remote is the repo host's (agentd's request carries it to the helper): neither names a host
  for (const name of ["git.ts", "workspaced.ts", "workspace-proto.ts"]) {
    const text = FILES.find((file) => file.name === name)?.text ?? "";
    assert.doesNotMatch(text, /github\.com/i, `${name} names github.com`);
  }
});

const TEST_DIR = import.meta.dirname;

/**
 * What `entries` reach through their imports (relative ones followed, types too): each import of a file under extensions/
 * or of a harness's library, as "FILE:LINE imports SPECIFIER". `read` is the files' text (a test plants an import).
 */
function extensionReach(entries: string[], read: (path: string) => string): string[] {
  const found: string[] = [];
  const seen = new Set<string>();
  const visit = (path: string): void => {
    if (seen.has(path)) return;
    seen.add(path);
    const text = read(path);
    for (const m of text.matchAll(SPECIFIER)) {
      const specifier = m[1] as string;
      const at = `${relative(join(TEST_DIR, "..", ".."), path)}:${lineOf(text, m.index ?? 0)} imports ${specifier}`;
      if (HARNESS_LIBRARY.test(specifier)) found.push(at);
      if (!specifier.startsWith(".")) continue;
      const target = resolve(dirname(path), specifier);
      if (isInside(EXTENSIONS, target)) found.push(at);
      else for (const file of [target, target.replace(/\.js$/, ".ts")]) if (/\.(ts|js|mjs)$/.test(file) && existsSync(file)) {
        visit(file);
        break;
      }
    }
  };
  for (const entry of entries) visit(entry);
  return found;
}

test("e2e:contracts imports no extension and no harness library, nor does what it loads: the core on the contracts' fakes alone", () => {
  const entries = readdirSync(TEST_DIR).filter((name) => /^e2e-contracts.*\.ts$/.test(name)).map((name) => join(TEST_DIR, name));
  assert.deepEqual(entries.map((path) => relative(TEST_DIR, path)).sort(), ["e2e-contracts-chat.test.ts", "e2e-contracts-harness.test.ts", "e2e-contracts-rig.ts", "e2e-contracts.test.ts"]);
  const read = (path: string): string => readFileSync(path, "utf8");
  assert.deepEqual(extensionReach(entries, read), []);
  // planted: OpenCode's client in the rig, and GitHub's server two imports away (the rig, the harness fake, its work
  // hook), each named at its line
  const plants: Record<string, string> = {
    [join(TEST_DIR, "e2e-contracts-rig.ts")]: 'import { createOpencodeClient } from "@opencode/client";\n',
    [join(CONTRACTS, "agent-harness@1", "work.ts")]: 'import { serve } from "../../extensions/github/src/serve/serve.ts";\n',
  };
  assert.deepEqual(extensionReach(entries, (path) => (plants[path] ?? "") + read(path)).sort(), [
    "contracts/agent-harness@1/work.ts:1 imports ../../extensions/github/src/serve/serve.ts",
    "runner/test/e2e-contracts-rig.ts:1 imports @opencode/client",
  ]);
});

test("size budgets: 600 lines in daemon/, 800 elsewhere in src/, and a listed file may only shrink", () => {
  const LISTED: Record<string, number> = {};
  const over = FILES.flatMap(({ name, text }) => {
    const lines = text.split("\n").length - (text.endsWith("\n") ? 1 : 0);
    const limit = LISTED[name] ?? (inDaemon(name) ? 600 : 800);
    return lines > limit ? [`${name}: ${lines} lines (limit ${limit})`] : [];
  });
  assert.deepEqual(over, []);
});

test("each state field is written only by its owner", () => {
  const OWNERS: Record<string, string> = {
    runs: "daemon/runstore.ts",
    threads: "daemon/threads.ts",
    last_repo: "daemon/threads.ts",
    mentions: "daemon/mentions.ts",
    spend: "daemon/costs.ts",
    unpriced_models: "daemon/costs.ts",
    server_instances: "daemon/instances.ts",
  };
  const field = `(${Object.keys(OWNERS).join("|")})`;
  const writes = [
    new RegExp(`\\bdata\\.${field}\\b(?:\\[[^\\]]*\\]|\\.\\w+)*\\s*(?:=(?!=)|\\?\\?=|\\+=|-=)`, "g"),
    new RegExp(`\\bdelete\\s+[\\w.]*\\bdata\\.${field}\\b`, "g"),
    new RegExp(`\\bdata\\.${field}\\b(?:\\[[^\\]]*\\]|\\.\\w+)*\\.(?:push|splice|pop|shift|unshift|sort|set|delete|clear)\\(`, "g"),
    new RegExp(`=\\s*(?:this\\.)?d\\.state\\.data\\.${field}\\s*;`, "g"),
  ];
  const EXCEPTIONS = new Set<string>();
  const found: string[] = [];
  for (const { name, text } of FILES.filter(({ name }) => inDaemon(name) || name === "agentd.ts")) {
    for (const pattern of writes) {
      for (const m of text.matchAll(pattern)) {
        const owner = OWNERS[m[1] as string];
        const line = text.split("\n")[lineOf(text, m.index ?? 0) - 1]?.trim() ?? "";
        if (name === owner || [...EXCEPTIONS].some((entry) => entry === `${name}: ${line.replace(/;$/, "")}`)) continue;
        found.push(`${name}:${lineOf(text, m.index ?? 0)} writes ${m[1]} (owner: ${owner}): ${line}`);
      }
    }
  }
  assert.deepEqual(found, []);
});

test("only the run store reads the runs in flight from the state", () => {
  const found = FILES.filter(({ name }) => name !== "daemon/runstore.ts" && name !== "state.ts").flatMap(({ name, text }) =>
    [...text.matchAll(/\bdata\.runs\b|\bstate\.runs\b/g)].map((m) => `${name}:${lineOf(text, m.index ?? 0)}`),
  );
  assert.deepEqual(found, []);
});

test("every ledger stage written under src/ is in the vocabulary (contracts.ts)", () => {
  const known = new Set<string>(LEDGER_STAGES);
  const unknown = FILES.flatMap(({ name, text }) =>
    [...text.matchAll(/\bstage:\s*"([a-z_]+)"/g)]
      .filter((m) => !known.has(m[1] as string))
      .map((m) => `${name}:${lineOf(text, m.index ?? 0)} ${m[1]}`),
  );
  assert.deepEqual(unknown, []);
});

test("no module-level mutable state in daemon/", () => {
  const found = FILES.filter(({ name }) => inDaemon(name)).flatMap(({ name, text }) =>
    [...text.matchAll(/^(?:export\s+)?(?:let|var)\s+\w+/gm)].map((m) => `${name}:${lineOf(text, m.index ?? 0)} ${m[0]}`),
  );
  assert.deepEqual(found, []);
});

// two copies of a contract's types.ts in one process (the core's and an extension's kit: a test, an in-process host)
// know each other's error: its brand, Symbol.for, is the same in every copy
test("a contract's error made by an extension's kit is the registry's, and the other way round", async () => {
  const registry = await import("../../contracts/trigger@1/types.ts");
  const kit = await import("../../extensions/github/contracts/trigger@1/types.ts");
  assert.notEqual(registry.HostError, kit.HostError, "two module copies");
  assert.ok(new kit.HostError("auth", "x") instanceof registry.HostError);
  assert.ok(registry.isHostError(new kit.HostError("rate", "x")) && kit.isHostError(new registry.HostError("rate", "x")));
  assert.ok(!registry.isHostError(new Error("x")) && !registry.isHostError(null) && !registry.isHostError({ kind: "auth" }));
  const harness = await import("../../contracts/agent-harness@1/types.ts");
  for (const id of ["opencode", "claude-code"]) {
    const copy = await import(`../../extensions/${id}/contracts/agent-harness@1/types.ts`);
    assert.ok(new copy.HarnessError("failed", "x") instanceof harness.HarnessError, id);
    assert.ok(copy.isHarnessError(new harness.HarnessError("failed", "x")), id);
  }
  assert.ok(!(new registry.HostError("auth", "x") instanceof harness.HarnessError), "a HostError is no HarnessError");
});
