// The smoke export's checks: a candidate configuration checked before the core swaps it in: opencode.jsonc against the
// pinned schema, the keys abox manages, then, when asked, a load by the release tree's OpenCode binary in a throwaway
// home with no key (never with plugins/ or package.json: the caller is root, and an extension's plugin is never
// imported as root). Answers `{ problems, notes }`; problems refuse the candidate.
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { join as joinPosix } from "node:path/posix";

import { field, isObj, Num, parse, stripJSONC, type Value } from "./json.ts";
import { SESSION_FILE } from "./session.ts";

export interface SmokeRequest {
  // files: the candidate config folder's files by their path under it (render's files)
  files: Record<string, string>;
  // config_dir: where they would be written (the lines name the files there)
  config_dir: string;
  // tree: the release tree (its runner's validator, its OpenCode binary); ext: this extension's folder
  tree: string;
  ext?: string;
  // load: also load the candidate with the release tree's OpenCode binary (never in the tests)
  load?: boolean;
  tmp?: string;
}

export interface SmokeAnswer {
  problems: string[];
  notes: string[];
}

const CONFIG = "opencode.jsonc";

type Check = (file: string, text: string, schema: string) => string[];

export async function smokeAll(request: SmokeRequest): Promise<SmokeAnswer> {
  const out: SmokeAnswer = { problems: [], notes: [] };
  const ext = request.ext ?? join(import.meta.dirname, "..");
  const file = joinPosix(request.config_dir, CONFIG);
  const text = request.files?.[CONFIG];
  if (text === undefined) {
    out.problems.push(`${file}: the render has no ${CONFIG}`);
    return out;
  }
  const schemaFile = join(ext, "config", "opencode.schema.json");
  let schema: string;
  try {
    schema = await readFile(schemaFile, "utf8");
  } catch {
    out.problems.push(`${schemaFile}: pinned schema missing`);
    return out;
  }
  // the runner's validator (its JSONC parser and ajv are the release tree's runner's modules)
  const { checkConfig } = (await import(join(request.tree, "runner", "src", "configcheck.ts"))) as { checkConfig: Check };
  const said = checkConfig(file, text, schema);
  if (said.length > 0) {
    out.problems.push(...said);
    return out;
  }
  out.notes.push(`valid: ${file} (OpenCode v2 schema)`);
  // the session folder's config (the person's server's): the same schema
  const layer = request.files?.[SESSION_FILE];
  if (layer !== undefined) {
    const bad = checkConfig(joinPosix(request.config_dir, SESSION_FILE), layer, schema);
    if (bad.length > 0) {
      out.problems.push(...bad);
      return out;
    }
  }
  let doc: Value;
  try {
    doc = parse(stripJSONC(text));
  } catch {
    out.problems.push(`${file}: invalid JSONC`);
    return out;
  }
  if (field(doc, "share") !== "disabled" || field(doc, "update") !== "disable") {
    out.problems.push(`${file}: must set share=disabled and update=disable`);
    return out;
  }
  if (!nonEmpty(field(doc, "permissions")) || !nonEmpty(field(doc, "policies"))) {
    out.problems.push(`${file}: the managed permissions/policies are missing`);
    return out;
  }
  if (request.load === true) await load(request, file, out);
  return out;
}

// nonEmpty: jq's `length > 0` (null is 0, a boolean has no length: false here).
function nonEmpty(v: Value | undefined): boolean {
  if (isObj(v)) return v.size > 0;
  if (Array.isArray(v)) return v.length > 0;
  if (typeof v === "string") return [...v].length > 0;
  if (v instanceof Num) return Number(v.text) !== 0;
  return false;
}

function run(bin: string, args: string[], env: NodeJS.ProcessEnv, cwd: string): Promise<{ ok: boolean; out: string }> {
  return new Promise((resolve) => {
    execFile(bin, args, { env, cwd, timeout: 60_000, maxBuffer: 16 << 20 }, (error, stdout, stderr) =>
      resolve({ ok: !error, out: `${stdout}${stderr}` }));
  });
}

// QUOTE_LINES and QUOTE_BYTES bound what a failed load quotes of OpenCode's output (security).
const QUOTE_LINES = 40;
const QUOTE_BYTES = 4 << 10;
// TOKEN: `harness status`'s token mask (the Go's mask.Tokens): an sk- key, a long run of key characters with a digit
// and a letter, a Bearer or token= value.
const TOKEN_VALUE = /(bearer\s+|token["']?\s*[=:]\s*)[^\s,}]+/gi;
const TOKEN_LIKE = /sk-[A-Za-z0-9_-]{8,}|[A-Za-z0-9+/=_.-]{24,}/g;

// quoted: OpenCode's output masked as the journal and `harness status` are, then cut at QUOTE_LINES and QUOTE_BYTES.
async function quoted(tree: string, text: string): Promise<string[]> {
  type Mask = { maskText: (t: string, secrets: readonly string[]) => string };
  const { maskText } = (await import(join(tree, "runner", "src", "mask.ts"))) as Mask;
  const masked = maskText(text, []).replace(TOKEN_VALUE, "$1[MASKED]").replace(TOKEN_LIKE, (run) =>
    run.startsWith("sk-") || (/[0-9]/.test(run) && /[A-Za-z]/.test(run)) ? "[MASKED]" : run);
  const lines = masked.replace(/\n+$/, "").split("\n");
  const out: string[] = [];
  let bytes = 0;
  for (const line of lines) {
    const size = Buffer.byteLength(line) + 1;
    if (out.length >= QUOTE_LINES || bytes + size > QUOTE_BYTES) break;
    out.push(line);
    bytes += size;
  }
  if (out.length < lines.length) out.push(`[${lines.length - out.length} more lines]`);
  return out;
}

// load: the release tree's binary, when it is a v2, loads a copy of the candidate in a throwaway home.
async function load(request: SmokeRequest, file: string, out: SmokeAnswer): Promise<void> {
  const bin = join(request.tree, "opencode", "bin", "opencode");
  const home = await mkdtemp(join(request.tmp || process.env.TMPDIR || "/tmp", "abox-opencode-smoke-"));
  try {
    const version = await run(bin, ["--version"], { PATH: "/usr/local/bin:/usr/bin:/bin", HOME: home }, home);
    if (!version.ok || !version.out.split("\n").some((l) => l.startsWith("opencode v2."))) return;
    const configDir = join(home, "opencode");
    for (const [rel, content] of Object.entries(request.files)) {
      const top = rel.split("/")[0];
      if (top === "plugins" || top === "package.json") continue;
      const to = join(configDir, rel);
      await mkdir(dirname(to), { recursive: true, mode: 0o700 });
      await writeFile(to, content, { mode: 0o600 });
    }
    const res = await run(bin, ["debug", "config", "--standalone"], {
      PATH: "/usr/local/bin:/usr/bin:/bin", HOME: home, XDG_CONFIG_HOME: `${home}/.config`, OPENCODE_CONFIG_DIR: configDir,
      OPENCODE_DISABLE_MODELS_FETCH: "1", OPENCODE_DISABLE_AUTOUPDATE: "1", DO_NOT_TRACK: "1", DISABLE_TELEMETRY: "1",
      OTEL_SDK_DISABLED: "true", OPENCODE_DISABLE_PROJECT_CONFIG: "1",
    }, home);
    if (!res.ok) {
      out.problems.push(`OpenCode could not load ${file}:`, ...(await quoted(request.tree, res.out)));
      return;
    }
    out.notes.push(`OpenCode load smoke OK (${CONFIG})`);
  } finally {
    await rm(home, { recursive: true, force: true });
  }
}
