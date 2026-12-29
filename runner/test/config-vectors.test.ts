import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { parseConfig } from "../src/config.js";

// The shared config vectors: the CLI's validator and parseConfig read the same documents. Each case records what
// parseConfig says (null: accepted; otherwise its exact error). ABOX_GOLDEN_UPDATE=1 rewrites the runner answers;
// review the diff first.
interface Vector {
  name: string;
  base?: string; // the config is this one of the file's bases
  set?: Record<string, unknown>; // with these values, by path (repos[0].slug)
  unset?: string[]; // and without these keys
  doc?: unknown; // or a config of its own
  runner: string | null;
}

const file = fileURLToPath(new URL("../../cli/testdata/config-vectors.json", import.meta.url));
const parsed = JSON.parse(readFileSync(file, "utf8")) as { cases: Vector[]; bases: Record<string, unknown>; limit_defaults: Record<string, unknown> };

/** Puts value at path in doc; no value takes the key away. */
function put(doc: unknown, path: string, value?: unknown): void {
  const steps = path.split(/[.[\]]+/).filter((s) => s !== "");
  const last = steps.pop() as string;
  const at = steps.reduce((o, s) => o[s] as Record<string, unknown>, doc as Record<string, unknown>);
  if (value === undefined) delete at[last];
  else at[last] = value;
}

function docOf(v: Vector): unknown {
  if (v.base === undefined) return v.doc;
  assert.ok(v.base in parsed.bases, `${v.name}: no base ${v.base}`);
  const doc = structuredClone(parsed.bases[v.base]);
  for (const [path, value] of Object.entries(v.set ?? {})) put(doc, path, value);
  for (const path of v.unset ?? []) put(doc, path);
  return doc;
}

const vectors = parsed.cases.map((v) => ({ ...v, doc: docOf(v) }));

test("there are vectors", () => {
  assert.ok(vectors.length >= 200, `only ${vectors.length} vectors`);
});

function says(doc: unknown): string | null {
  try {
    parseConfig(doc);
    return null;
  } catch (e) {
    return (e as Error).message;
  }
}

if (process.env.ABOX_GOLDEN_UPDATE === "1") {
  const lines = readFileSync(file, "utf8").split("\n");
  const at = lines.flatMap((line, i) => (/^ {4}\{"name":/.test(line) ? [i] : []));
  assert.equal(at.length, vectors.length, "one line per case");
  vectors.forEach((v, n) => {
    const i = at[n] as number;
    v.runner = says(v.doc);
    // the rest of the line stays as it is written: 4.0 is no longer 4.0 once JavaScript has read it
    lines[i] = (lines[i] as string).replace(/"runner":(null|"(?:[^"\\]|\\.)*")(?=(,"divergence":"(?:[^"\\]|\\.)*")?\},?$)/, () => `"runner":${JSON.stringify(v.runner)}`);
  });
  writeFileSync(file, lines.join("\n"));
}

test("the limits' defaults are the vector's", () => {
  const limits = parseConfig({ schema_version: 4, admin_user: "admin", repos: [] }).limits;
  assert.deepEqual({ ...limits }, parsed.limit_defaults);
});

test("parseConfig says what the vectors recorded", () => {
  const wrong: string[] = [];
  for (const v of vectors) {
    const got = says(v.doc);
    if (got !== v.runner) wrong.push(`${v.name}: got ${JSON.stringify(got)}, recorded ${JSON.stringify(v.runner)}`);
  }
  assert.deepEqual(wrong, []);
});
