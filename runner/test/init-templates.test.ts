// abox ext init's variants as the Go test records them (cli/internal/cmds/extcmd/testdata/golden/init-VARIANT/): each
// one with tests (--provides K's) runs them as its author does (npm test: node --test test/*.test.ts) with this Node,
// the box's major; the others have none. A golden holds no contracts/, icon.png or test/run.ts, and of
// abox-ext.d.ts only its own end, so each runs in a copy with those added as ext init adds them. The registry's files are the
// provided contract's contract.json, types.ts, fake.ts and check.ts (and trigger@1's types.ts, which repo-host@1's
// imports), and contracts/lib/check.ts, listen.ts, serve.ts and host-error.ts. A change to the templates fails
// here or in the Go test until the goldens are recorded again: `cd cli && ABOX_GOLDEN_UPDATE=1 go test
// ./internal/cmds/extcmd/ -run InitVariants`.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { cpSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { stripTypeScriptTypes } from "node:module";
import { join } from "node:path";
import { test } from "node:test";

const ROOT = join(import.meta.dirname, "..", "..");
const GOLDEN = join(ROOT, "cli", "internal", "cmds", "extcmd", "testdata", "golden");
const variants = readdirSync(GOLDEN).filter((d) => d.startsWith("init-")).sort();
const TEST = "node --test test/*.test.ts";

test("every variant is recorded", () => {
  assert.deepEqual(variants, ["init-compose", "init-page", "init-plain", "init-provides-repo-host-1",
    "init-provides-trigger-1", "init-service", "init-service-typecheck", "init-skill", "init-typecheck"]);
});

// The types that every extension has: a golden's abox-ext.d.ts is what follows them.
const AUTHORING = join(ROOT, "cli", "internal", "ext", "authoring");
const FIXED_TYPES = ["abox-ext.d.ts", "abox-kit.d.ts"].map((f) => readFileSync(join(AUTHORING, "types", f), "utf8")).join("\n");

// A copy of the variant as ext init writes it: a --provides one with the registry's files it adds under contracts/.
function copy(v: string): string {
  const golden = join(GOLDEN, v);
  const dir = mkdtempSync(join(tmpdir(), "abox-init-"));
  cpSync(golden, dir, { recursive: true });
  cpSync(join(AUTHORING, "icon.png"), join(dir, "icon.png"));
  const types = join(dir, "abox-ext.d.ts");
  if (existsSync(types)) writeFileSync(types, FIXED_TYPES + readFileSync(types, "utf8"));
  const { provides = {} } = JSON.parse(readFileSync(join(golden, "extension.json"), "utf8")) as { provides?: Record<string, unknown> };
  if (Object.keys(provides).length === 0) return dir;
  cpSync(join(AUTHORING, "tests", "tree", "test", "run.ts"), join(dir, "test", "run.ts"));
  const copies = ["contracts/lib/check.ts", "contracts/lib/host-error.ts", "contracts/lib/listen.ts", "contracts/lib/serve.ts", "contracts/trigger@1/types.ts"];
  for (const k of Object.keys(provides)) copies.push(...["contract.json", "types.ts", "fake.ts", "check.ts"].map((f) => `contracts/${k}/${f}`));
  for (const rel of copies) cpSync(join(ROOT, rel), join(dir, rel));
  return dir;
}

interface Declared {
  ops?: Record<string, { run?: unknown }>;
  services?: Record<string, { run?: unknown }>;
  checks?: { name?: string; command?: unknown }[];
}

// What `ext validate` asks of the entry with the box's Node (the Go test has none): every declaration with no command
// is an export of main.ts, a function.
for (const v of variants) {
  test(`${v}: main.ts exports what extension.json declares with no command`, async () => {
    const golden = join(GOLDEN, v);
    const m = JSON.parse(readFileSync(join(golden, "extension.json"), "utf8")) as Declared;
    const entry = (await import(join(golden, "main.ts"))) as Record<string, Record<string, unknown> | undefined>;
    // a compose.yaml is the program of the service named after the extension (the Compose convention)
    const composed = existsSync(join(golden, "compose.yaml")) ? "hello" : "";
    const want: string[] = [];
    for (const [kind, table] of [["ops", m.ops], ["services", m.services]] as const) {
      for (const [name, d] of Object.entries(table ?? {})) {
        if (d.run === undefined && !(kind === "services" && name === composed)) want.push(`${kind}.${name}`);
      }
    }
    for (const c of m.checks ?? []) if (c.command === undefined && c.name) want.push(`checks.${c.name}`);
    assert.ok(want.includes("ops.hello"), v);
    for (const w of want) {
      const [kind = "", name = ""] = w.split(".");
      assert.equal(typeof entry[kind]?.[name], "function", `${v}: ${w}`);
    }
  });
}

// The page's TypeScript strips as the box strips it when it places the page (Node's strip mode).
test("init-page: page.ts strips", () => {
  const out = stripTypeScriptTypes(readFileSync(join(GOLDEN, "init-page", "page.ts"), "utf8"), { mode: "strip" });
  assert.match(out, /abox\.op\s*\("ext\.status"/);
  assert.doesNotMatch(out, /declare const|as HTMLElement/);
});

for (const v of variants) {
  test(`${v}: its tests pass`, async (t) => {
    const golden = join(GOLDEN, v);
    const file = join(golden, "package.json");
    const pkg = existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as { scripts: Record<string, string> }) : { scripts: {} };
    if (!v.startsWith("init-provides-")) {
      assert.equal(pkg.scripts.test, undefined);
      return;
    }
    assert.equal(pkg.scripts.test, TEST);
    const dir = copy(v);
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    // the script's own words, Node for node and no shell: Node expands the pattern itself
    const args = TEST.split(" ").slice(1);
    // the child's own environment: no tsx loader, nothing of the host's abox
    const env = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };
    const r = await new Promise<{ code: number; out: string }>((resolve) => {
      execFile(process.execPath, args, { cwd: dir, env, timeout: 60_000 }, (e, stdout, stderr) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out: stdout + stderr }));
    });
    assert.equal(r.code, 0, r.out);
    // the reporter's summary (spec's ℹ, or tap's #): some tests ran, none failed
    assert.match(r.out, /^\S+ pass [1-9]/m, r.out);
    assert.match(r.out, /^\S+ fail 0$/m, r.out);
  });
}

// abox ext types --for DIR's types, typechecked as an author checks them (npm run check: tsc on the folder's own
// tsconfig.json), each folder on its own: its abox-ext.d.ts is a whole module "abox:ext". A proof file pins the types:
// Equal fails on any and unknown, so the fixed half alone (any op) fails it.
const TSC = join(ROOT, "runner", "node_modules", "typescript", "bin", "tsc");
const EQUAL = "type Equal<A, B> = (<T>() => T extends A ? 1 : 2) extends (<T>() => T extends B ? 1 : 2) ? true : false;\n";

function tsc(dir: string, include: string[], proofs: string[], tail = ""): Promise<{ code: number; out: string }> {
  writeFileSync(join(dir, "proof.ts"), `import type * as X from "abox:ext";\n${EQUAL}` +
    proofs.map((p, i) => `export const p${i}: Equal<${p}> = true;\n`).join("") + tail);
  const typeRoots = [join(ROOT, "runner", "node_modules", "@types")]; // the folder has no node_modules (no npm install)
  writeFileSync(join(dir, "tsconfig.proof.json"), JSON.stringify({ extends: "./tsconfig.json", include: [...include, "proof.ts"],
    compilerOptions: { typeRoots } }));
  return new Promise((resolve) => {
    execFile(process.execPath, [TSC, "-p", "tsconfig.proof.json"], { cwd: dir, timeout: 120_000 }, (e, stdout, stderr) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out: stdout + stderr }));
  });
}

// The typed variants (--typecheck, --provides K) hold a tsconfig.json and their own abox-ext.d.ts: each is typechecked
// alone, its services and tests with it, never inside the runner's program (whose "abox:ext" is the fixed half only).
const typed = variants.filter((d) => existsSync(join(GOLDEN, d, "tsconfig.json")));

test("the typed variants are the --typecheck and --provides ones", () => {
  assert.deepEqual(typed, ["init-provides-repo-host-1", "init-provides-trigger-1", "init-service-typecheck", "init-typecheck"]);
});

for (const v of typed) {
  test(`${v}: npm run check passes on its own types: args.name is string | undefined, no narrowing`, async (t) => {
    const dir = copy(v);
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const { include } = JSON.parse(readFileSync(join(dir, "tsconfig.json"), "utf8")) as { include: string[] };
    assert.ok(include.includes("abox-ext.d.ts") && existsSync(join(dir, "abox-ext.d.ts")), v);
    const r = await tsc(dir, include, [`Parameters<X.Ops["hello"]>[0]["args"]["name"], string | undefined`,
      `Parameters<X.Ops["hello"]>[1]["options"], X.Options`]);
    assert.equal(r.code, 0, r.out);
  });
}

// The Go test's manifest of every option and argument kind (testdata/golden/types-for.d.ts: what EntryTypesFor adds
// after the fixed module and the kit): it typechecks, each type is the manifest's, and an op reads ctx.options typed.
test("ext types --for: every kind of option and argument types as its manifest says", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-types-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "abox-ext.d.ts"), FIXED_TYPES + readFileSync(join(GOLDEN, "types-for.d.ts"), "utf8"));
  writeFileSync(join(dir, "package.json"), JSON.stringify({ type: "module" }));
  writeFileSync(join(dir, "tsconfig.json"), JSON.stringify({ compilerOptions: { target: "es2024", module: "nodenext",
    moduleResolution: "nodenext", strict: true, noEmit: true, verbatimModuleSyntax: true, types: ["node"], skipLibCheck: true } }));
  const r = await tsc(dir, ["abox-ext.d.ts"], [
    `X.Options["greeting"], string`, `X.Options["name"], string | undefined`, `X.Options["level"], "low" | "high"`,
    `X.Options["size"], 1 | 2.5 | undefined`, `X.Options["retries"], number | undefined`, `X.Options["verbose"], boolean | undefined`,
    `X.Options["tags"], unknown[] | undefined`, `X.Options["odd-key"], unknown`, `NonNullable<X.Options["db"]>["host"], string`,
    `NonNullable<X.Options["db"]>["port"], number | undefined`, `X.Options["pool"]["name"], string | undefined`,
    `X.Options["pool"]["size"], number`, `X.DeployAppArgs["token"], string | undefined`,
    `X.DeployAppArgs["env"], "dev" | "prod" | undefined`, `Parameters<X.Ops["hello"]>[0]["args"]["name"], string | undefined`,
    `X.Services["beat"], X.Service<X.Options>`, `X.Checks["ready"], X.Check<X.Options>`,
  ], `export const ops: X.Ops = { hello: ({ args }, ctx) => ctx.options.greeting + (args.name ?? ""), deploy_app: () => 1, status: () => 1 };\n`);
  assert.equal(r.code, 0, r.out);
});
