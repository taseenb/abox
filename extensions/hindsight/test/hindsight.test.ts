// Memory's TypeScript (extensions/hindsight: compose.ts and the entry main.ts) against a fake docker on PATH. The fake logs
// each call's words and the names (never the values) of the HINDSIGHT_* and DOCKER_CONFIG variables it got;
// its state (images, containers, running containers) is a few files in the world's folder.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import {
  chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, realpathSync, statSync, writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { hindsightProvider, openAICompatible, plan } from "../compose.ts";
import { check, checks, restoreFrom } from "../main.ts";
import { type Env, Failure, type Io } from "../pg.ts";

const tree = realpathSync(join(import.meta.dirname, ".."));
const runner = join(import.meta.dirname, "..", "..", "..", "runner", "src", "extmain.ts");
const hsImage = `ghcr.io/taseenb/abox-hindsight:1.2.3-slim-onnx@sha256:${"a".repeat(64)}`;
const dbImage = `docker.io/pgvector/pgvector:pg18@sha256:${"b".repeat(64)}`;
const images = JSON.stringify({ hindsight: hsImage, db: dbImage });

// no ${…} in it: it is a JavaScript template
const fakeDocker = `#!/bin/sh
D="$FAKE_DIR"
echo "docker $*" >> "$D/log"
names=$(env | awk -F= '/^(HINDSIGHT_[A-Z_]*|DOCKER_CONFIG)=/ {print $1}' | sort | tr '\\n' ' ')
[ -n "$DOCKER_CONFIG" ] && [ -d "$DOCKER_CONFIG" ] && names="$names(dir)"
echo "$names" >> "$D/env"
has() { grep -qxF "$2" "$D/$1" 2>/dev/null; }
drop() { grep -vxF "$2" "$D/$1" > "$D/$1.new" 2>/dev/null; mv "$D/$1.new" "$D/$1"; }
case "$1 $2" in
  "info "*) [ "$FAKE_DOWN" != 1 ] ;;
  "image inspect") has images "$3" ;;
  "compose "*) exit "$(cat "$D/compose-exit" 2>/dev/null || echo 0)" ;;
  "container inspect")
    if [ "$3" = --format ]; then has running "$5" && echo true || echo false; else has containers "$3"; fi ;;
  "stop --time")
    shift 3; code=0
    for c in "$@"; do if has containers "$c"; then drop running "$c"; else code=1; fi; done
    exit $code ;;
  "start "*) has containers "$2" && echo "$2" >> "$D/running" ;;
  "inspect --format")
    n=$(($(cat "$D/health-calls" 2>/dev/null || echo 0) + 1)); echo "$n" > "$D/health-calls"
    if [ "$n" -ge "$(cat "$D/healthy-after" 2>/dev/null || echo 1)" ]; then echo healthy; else echo starting; fi ;;
  "exec "*)
    case "$*" in
      *pg_isready*) [ "$FAKE_READY" != 0 ] ;;
      *RENAME*) [ "$FAKE_RENAME" != 0 ] ;;
      *psql*) echo " 0.8.1 " ;;
      *pg_dump*) printf '%s' "$FAKE_DUMP" ;;
      *pg_restore*) cat > "$D/restored"; [ "$FAKE_RESTORE" != 0 ] ;;
    esac ;;
esac
`;

interface World {
  dir: string;
  data: string;
  dumps: string;
  io: Io;
  slept: number[];
  said: string[];
  set(file: string, ...lines: string[]): void;
  log(): string[];
  names(): string[];
  node(file: string, args: string[], env?: Env): Promise<{ code: number; out: string }>;
  entry(kind: string, name: string, args: string[], env?: Env): Promise<{ code: number; out: string }>;
}

function world(env: Env = {}): World {
  const dir = mkdtempSync(join(tmpdir(), "hindsight-ts-"));
  const bin = join(dir, "bin");
  mkdirSync(bin);
  writeFileSync(join(bin, "docker"), fakeDocker);
  chmodSync(join(bin, "docker"), 0o755);
  const data = join(dir, "data");
  const dumps = join(dir, "dumps");
  mkdirSync(dumps);
  mkdirSync(join(dir, "docker-config"));
  mkdirSync(join(dir, "tmp"));
  for (const f of ["log", "env"]) {
    writeFileSync(join(dir, f), "");
  }
  const base: Env = { PATH: `${bin}:${process.env.PATH}`, FAKE_DIR: dir, ABOX_EXT_IMAGES: images, ...env };
  const slept: number[] = [];
  const said: string[] = [];
  let clock = 1_000_000;
  const io: Io = {
    env: { ...base, DOCKER_CONFIG: join(dir, "docker-config") },
    sleep: (ms) => {
      slept.push(ms);
      clock += ms;
    },
    now: () => clock,
    say: (m) => said.push(m),
    warn: (m) => said.push(m),
  };
  const lines = (f: string) => readFileSync(join(dir, f), "utf8").split("\n").filter((l) => l !== "");
  const run = (argv: string[], extra: Env) => new Promise<{ code: number; out: string }>((resolve) => {
    execFile(process.execPath, argv, { env: { ...base, TMPDIR: join(dir, "tmp"), ...extra } as NodeJS.ProcessEnv },
      (err, stdout, stderr) => resolve({ code: err ? Number((err as { code?: number }).code ?? 1) : 0, out: stdout + stderr }));
  });
  return {
    dir, data, dumps, io, slept, said,
    set: (file, ...l) => writeFileSync(join(dir, file), l.map((x) => `${x}\n`).join("")),
    log: () => lines("log"),
    names: () => lines("env"),
    // a program run by Node as the box runs it: its own environment only (TMPDIR: where its DOCKER_CONFIG goes)
    node: (file, args, extra = {}) => run([join(tree, file), ...args], extra),
    // the entry's export, through abox's runner, as the engine runs a declaration with no command
    entry: (kind, name, args, extra = {}) => run([runner, kind, name, join(tree, "main.ts"), ...args], extra),
  };
}

// what abox gives every unit of an extension with a compose.yaml, then the manifest's env
const compose: Env = {
  COMPOSE_PROJECT_NAME: "abox-hindsight", ABOX_BRIDGE: "abx-0123456789a", COMPOSE_FILE: "/T/compose.yaml", DOCKER_CONFIG: "/tmp/docker",
  ABOX_IMAGE_HINDSIGHT: hsImage, ABOX_IMAGE_DB: dbImage,
};
const unit: Env = {
  ...compose, HINDSIGHT_UI_PORT: "19999",
  HINDSIGHT_API_PORT: "18888", HINDSIGHT_LLM_API: "openai", HINDSIGHT_LLM_PROVIDER: "deepseek", HINDSIGHT_LLM_MODEL: "deepseek-flash", HINDSIGHT_LLM_BASE_URL: "https://api.deepseek.com",
  HINDSIGHT_LLM_REASONING: "", HINDSIGHT_LLM_CREDENTIAL: "provider_deepseek",
};
const secrets: Record<string, string> = { hindsight_db_password: "pw/db+1", provider_deepseek: "sk-the-key" };
const read = (name: string) => secrets[name] ?? assert.fail(`read ${name}`);

test("plan: the child's args and environment, the model per API class, the secrets only in the environment", () => {
  const p = plan("up", { ...unit, HINDSIGHT_API_LLM_BASE_URL: "stale", HINDSIGHT_API_LLM_API_KEY: "stale" }, read);
  // the project, the file and the images are the unit's (abox's convention): no -p, -f or --project-directory
  assert.deepEqual(p.args, ["compose", "up", "-d", "--remove-orphans"]);
  assert.equal(p.args.some((a) => a.includes("pw/db") || a.includes("sk-the-key")), false);
  const e = p.env;
  for (const [name, value] of Object.entries(compose)) {
    assert.equal(e[name], value, name);
  }
  assert.equal(e.HINDSIGHT_UI_PORT, "19999");
  // the API's port, beside the UI's (the plugin calls it on the box's loopback)
  assert.equal(e.HINDSIGHT_API_PORT, "18888");
  assert.deepEqual([e.HINDSIGHT_API_LLM_PROVIDER, e.HINDSIGHT_API_LLM_MODEL, e.HINDSIGHT_API_LLM_BASE_URL, e.HINDSIGHT_API_LLM_REASONING_EFFORT],
    ["deepseek", "deepseek-flash", "https://api.deepseek.com", "none"]);
  assert.equal(e.HINDSIGHT_DB_PASSWORD, "pw/db+1");
  assert.equal(e.HINDSIGHT_API_LLM_API_KEY, "sk-the-key");
  assert.equal(e.HINDSIGHT_API_DATABASE_URL, "postgresql://hindsight:pw%2Fdb%2B1@db:5432/hindsight");

  // an openai-class provider Hindsight does not know (a custom one, OpenAI's own) is Hindsight's openai, the base URL kept
  for (const id of ["mine", "openai", "llamacpp", ""]) {
    const other = plan("up", { ...unit, HINDSIGHT_LLM_PROVIDER: id }, read).env;
    assert.deepEqual([other.HINDSIGHT_API_LLM_PROVIDER, other.HINDSIGHT_API_LLM_BASE_URL], ["openai", "https://api.deepseek.com"], id);
  }
  for (const id of openAICompatible) {
    assert.equal(hindsightProvider("openai", id), id);
  }
  // openai without a base URL, a reasoning given: a bare name never set empty
  const plain = plan("up", { ...unit, HINDSIGHT_LLM_BASE_URL: "", HINDSIGHT_LLM_REASONING: "high" }, read).env;
  assert.equal("HINDSIGHT_API_LLM_BASE_URL" in plain, false);
  assert.equal(plain.HINDSIGHT_API_LLM_REASONING_EFFORT, "high");
  // the native classes (the provider id given is Hindsight's too, deepseek here: the class wins): no base URL, no
  // reasoning, even a stale one of the unit's environment
  for (const api of ["anthropic", "gemini"]) {
    const native = plan("up", { ...unit, HINDSIGHT_LLM_API: api, HINDSIGHT_LLM_REASONING: "high",
      HINDSIGHT_API_LLM_REASONING_EFFORT: "stale" }, read).env;
    assert.equal(native.HINDSIGHT_API_LLM_PROVIDER, api);
    assert.equal("HINDSIGHT_API_LLM_BASE_URL" in native || "HINDSIGHT_API_LLM_REASONING_EFFORT" in native, false);
  }

  // stop: the API's container
  assert.deepEqual(plan("stop", compose, read), { args: ["stop", "--time", "75", "abox-hindsight"], env: compose });

  for (const [bad, want] of [
    [{ HINDSIGHT_LLM_API: "ollama" }, /HINDSIGHT_LLM_API is "ollama"/],
    [{ HINDSIGHT_LLM_CREDENTIAL: "../etc/shadow" }, /not a provider's key/],
    [{ HINDSIGHT_LLM_CREDENTIAL: "github_token" }, /not a provider's key/],
    [{ HINDSIGHT_UI_PORT: "9999x" }, /HINDSIGHT_UI_PORT is "9999x", not a port/],
    [{ HINDSIGHT_API_PORT: "" }, /HINDSIGHT_API_PORT is not set/],
    [{ HINDSIGHT_API_PORT: "70000" }, /HINDSIGHT_API_PORT is "70000", not a port/],
    [{ HINDSIGHT_API_PORT: "19999" }, /HINDSIGHT_API_PORT is 19999, the UI's port too/],
  ] as [Env, RegExp][]) {
    assert.throws(() => plan("up", { ...unit, ...bad }, read), (e: unknown) => e instanceof Failure && want.test(e.message));
  }
  assert.throws(() => plan("down", unit, read), /usage: compose.ts up\|stop/);
});

test("compose.ts up runs Compose with the secrets in its environment only, and exits with its code", async () => {
  const w = world();
  const creds = join(w.dir, "creds");
  mkdirSync(creds);
  for (const [name, value] of Object.entries(secrets)) {
    writeFileSync(join(creds, name), `${value}\n`);
  }
  const env = { ...unit, DOCKER_CONFIG: join(w.dir, "docker-config"), CREDENTIALS_DIRECTORY: creds };
  const r = await w.node("compose.ts", ["up"], env);
  assert.equal(r.code, 0, r.out);
  assert.deepEqual(w.log(), ["docker compose up -d --remove-orphans"]);
  assert.deepEqual(w.names(), ["DOCKER_CONFIG HINDSIGHT_API_DATABASE_URL HINDSIGHT_API_LLM_API_KEY HINDSIGHT_API_LLM_BASE_URL " +
    "HINDSIGHT_API_LLM_MODEL HINDSIGHT_API_LLM_PROVIDER HINDSIGHT_API_LLM_REASONING_EFFORT HINDSIGHT_API_PORT " +
    "HINDSIGHT_DB_PASSWORD HINDSIGHT_LLM_API HINDSIGHT_LLM_BASE_URL HINDSIGHT_LLM_CREDENTIAL HINDSIGHT_LLM_MODEL " +
    "HINDSIGHT_LLM_PROVIDER HINDSIGHT_LLM_REASONING HINDSIGHT_UI_PORT (dir)"]);
  // no secret in its words, its output or a file; its DOCKER_CONFIG is the unit's
  for (const text of [readFileSync(join(w.dir, "log"), "utf8"), r.out]) {
    assert.doesNotMatch(text, /pw\/db|sk-the-key/);
  }
  assert.deepEqual(readdirSync(join(w.dir, "tmp")), []);

  w.set("compose-exit", "3");
  assert.equal((await w.node("compose.ts", ["up"], env)).code, 3);
  const nokey = await w.node("compose.ts", ["up"], { ...env, HINDSIGHT_LLM_CREDENTIAL: "provider_other" });
  assert.equal(nokey.code, 1);
  assert.match(nokey.out, /hindsight: the unit has no credential provider_other/);
});

// The UI and the API publish on the box's loopback, and nothing else is published.
test("the UI's and the API's ports are published on 127.0.0.1", () => {
  const ports = readFileSync(join(tree, "compose.yaml"), "utf8").split("\n").filter((l) => /^ {6}- ".*:\d+"$/.test(l));
  assert.deepEqual(ports.map((l) => l.trim()), [
    '- "127.0.0.1:${HINDSIGHT_UI_PORT:?the UI port missing}:9999"',
    '- "127.0.0.1:${HINDSIGHT_API_PORT:?the API port missing}:8888"',
  ]);
});

test("compose.ts stop stops the API's container; one that is gone is nothing to stop", async () => {
  const w = world();
  w.set("containers", "abox-hindsight", "abox-hindsight-db");
  w.set("running", "abox-hindsight", "abox-hindsight-db");
  const env = { DOCKER_CONFIG: join(w.dir, "docker-config") };
  assert.equal((await w.node("compose.ts", ["stop"], env)).code, 0);
  assert.deepEqual(w.log(), ["docker stop --time 75 abox-hindsight"]);
  assert.deepEqual(w.names(), ["DOCKER_CONFIG (dir)"]);
  assert.deepEqual(readFileSync(join(w.dir, "running"), "utf8").trim(), "abox-hindsight-db");
  w.set("containers");
  const gone = await w.node("compose.ts", ["stop"], env);
  assert.equal(gone.code, 0);
  assert.match(gone.out, /abox-hindsight is not there: nothing to stop/);
});

// compose.yaml at the root implies Memory's Docker access and its service's account and kind; abox makes the bind
// mounts' folders for the containers' accounts (data.owners): Memory has no up hook.
test("the manifest owns the bind mounts' folders, with no up hook", () => {
  const m = JSON.parse(readFileSync(join(tree, "extension.json"), "utf8"));
  assert.deepEqual(m.data.owners, { "/var/lib/hindsight/postgres": 999, "/var/lib/hindsight/hf-cache": 1000 });
  assert.equal(m.hooks, undefined);
  assert.equal(existsSync(join(tree, "compose.yaml")), true);
  assert.deepEqual([m.requires, m.capabilities.docker.compose, m.services.hindsight.as, m.services.hindsight.type], [undefined, undefined, undefined, undefined]);
  assert.equal(existsSync(join(tree, "hooks")), false);
});

// each harness's plugin maps the projects' folders under the plugin's own key (mapPathToBank), the bank's form
// the plugin's default template with {name} (coding-agent::{gitProject}), so a member keeps its repository's bank.
test("the manifest maps the projects' folders to banks for each harness's plugin", () => {
  const m = JSON.parse(readFileSync(join(tree, "extension.json"), "utf8"));
  for (const block of Object.values(m.harness) as { plugins: { config: { trees: string; folders: unknown } }[] }[]) {
    for (const pl of block.plugins) {
      assert.deepEqual([pl.config.trees, pl.config.folders], ["optInPaths", { key: "mapPathToBank", name: "coding-agent::{name}" }]);
    }
  }
});

// The check and the data hooks are the entry's exports (no command, no hooks/ folder); the plugin's configuration is
// inline; the service keeps its explicit program (a wrapper around docker compose).
test("the manifest's check and hooks name the entry's exports, which the runner calls", async () => {
  const m = JSON.parse(readFileSync(join(tree, "extension.json"), "utf8"));
  assert.deepEqual(m.checks, [{ name: "memory", timeout: 30 }]);
  assert.deepEqual([m.data.backup, m.data.restore], [true, true]);
  assert.equal(m.harness.opencode.plugins[0].config.content.apiUrl, "http://127.0.0.1:{{options.ports.api}}");
  assert.deepEqual(m.services.hindsight.run, ["{{node}}", "{{ext.dir}}/compose.ts", "up"]);
  for (const gone of ["bin", "hooks", "files"]) {
    assert.equal(existsSync(join(tree, gone)), false, gone);
  }
  const entry = await import(join(tree, "main.ts"));
  assert.deepEqual([typeof entry.checks.memory, typeof entry.backup, typeof entry.restore], ["function", "function", "function"]);

  const w = world();
  w.set("images", hsImage, dbImage);
  const ok = await w.entry("check", "memory", []);
  assert.equal(ok.code, 0, ok.out);
  assert.match(ok.out, /hindsight: ok {3}pgvector: version 0\.8\.1/);
  const bad = world({ FAKE_READY: "0" });
  const r = await bad.entry("check", "memory", []);
  assert.equal(r.code, 1);
  assert.match(r.out, /hindsight: FAIL database: pg_isready failed\n[^]*hindsight: 4 of Memory's checks failed/);
  assert.deepEqual(readdirSync(join(bad.dir, "tmp")), []);
});

// the runner gives the check its environment in ctx.env (ABOX_EXT_IMAGES, PATH): the process's is not read
test("checks.memory reads the environment its context gives, not the process's", async () => {
  const w = world();
  w.set("images", hsImage, dbImage);
  const { DOCKER_CONFIG: _, ...env } = w.io.env;
  assert.equal(process.env.ABOX_EXT_IMAGES, undefined);
  const lines: string[] = [];
  const verdict = await checks.memory?.({ log: (l) => void lines.push(l), options: {}, env, box: {} });
  assert.equal(verdict, true, lines.join("\n"));
  assert.ok(lines.includes(`hindsight: ok   image hindsight: ${hsImage}`), lines.join("\n"));
});

test("check: one line each, the failures counted", () => {
  const w = world();
  w.set("images", hsImage, dbImage);
  assert.equal(check(w.io), 0);
  assert.deepEqual(w.said, [`ok   image hindsight: ${hsImage}`, `ok   image db: ${dbImage}`,
    "ok   database: pg_isready", "ok   pgvector: version 0.8.1"]);

  const bad = world({ FAKE_READY: "0" });
  bad.set("images", dbImage);
  assert.equal(check(bad.io), 3);
  assert.deepEqual(bad.said.filter((l) => l.startsWith("FAIL")), [
    `FAIL image hindsight: ${hsImage} is not present. Run sudo abox config sync to pull it`,
    "FAIL database: pg_isready failed", "FAIL pgvector: not checked because the database is not ready"]);
  assert.equal(bad.log().some((l) => l.includes("psql")), false);
});

// The Compose file's service NAME: its lines, from its key to the next service's or its comment (or the file's end).
function composeService(name: string): string {
  const text = readFileSync(join(tree, "compose.yaml"), "utf8");
  const start = text.indexOf(`\n  ${name}:\n`);
  assert.ok(start >= 0, `the Compose file has no service ${name}`);
  const rest = text.slice(start + 1);
  const end = rest.slice(1).search(/\n {2}[a-z#]|\n[a-z]/);
  return end < 0 ? rest : rest.slice(0, end + 2);
}

// The API listens on its container's addresses (the image's default) for Docker to publish; HINDSIGHT_API_HOST goes.
test("every caller in the API's container asks 127.0.0.1, and the API's address is the image's default", () => {
  const api = composeService("hindsight");
  for (const row of ["HINDSIGHT_API_HEALTH_URL=http://127.0.0.1:8888/health",
    "HINDSIGHT_CP_DATAPLANE_API_URL=http://127.0.0.1:8888"]) {
    assert.ok(api.includes(`\n      - ${row}\n`), `the API's environment has no ${row}`);
  }
  assert.doesNotMatch(api, /HINDSIGHT_API_HOST/);
  assert.doesNotMatch(api.split("\n").filter((l) => !/^\s*#/.test(l)).join("\n"), /localhost|0\.0\.0\.0/);
  assert.match(api, /urlopen\('http:\/\/127\.0\.0\.1:8888\/health'/);
  // each is set once (the static settings are the same environment)
  for (const name of ["HINDSIGHT_API_HEALTH_URL", "HINDSIGHT_CP_DATAPLANE_API_URL"]) {
    assert.equal(api.split("\n").filter((l) => l.startsWith(`      - ${name}=`)).length, 1, name);
  }
});

// memory@1's endpoint is the API's published URL (provides.memory@1.url): no socket service, image or folder of its own
test("the Compose file has no socket service: the API, its database and the database's init only", () => {
  const text = readFileSync(join(tree, "compose.yaml"), "utf8");
  const services = text.slice(text.indexOf("\nservices:\n")).match(/^ {2}[a-z][a-z0-9-]*:$/gm)?.map((l) => l.trim().slice(0, -1));
  assert.deepEqual(services, ["db", "db-init", "hindsight"]);
  assert.doesNotMatch(text, /socat|\/run\/hindsight|SOCKET_IMAGE/);
  const manifest = JSON.parse(readFileSync(join(tree, "extension.json"), "utf8"));
  assert.deepEqual(Object.keys(manifest.capabilities.docker.images), ["hindsight", "db"]);
  // the images by abox's names for them (ABOX_IMAGE_NAME)
  assert.deepEqual([...text.matchAll(/image: \$\{(ABOX_IMAGE_[A-Z]+):\?/g)].map((m) => m[1]), ["ABOX_IMAGE_DB", "ABOX_IMAGE_DB", "ABOX_IMAGE_HINDSIGHT"]);
  // the static settings are the API's environment: no env_file, no files/ beside the manifest
  assert.doesNotMatch(text, /env_file/);
  assert.match(composeService("hindsight"), /\n {6}- OTEL_SDK_DISABLED=true\n/);
  // no whole transcript is kept: the server has no live sessions, and neither harness's plugin asks for one
  assert.match(composeService("hindsight"), /\n {6}- HINDSIGHT_API_ENABLE_SESSIONS=false\n/);
  assert.match(composeService("hindsight"), /\n {6}- HINDSIGHT_API_ENABLE_KB=false\n/);
  for (const harness of ["opencode", "claude-code"]) {
    assert.equal(manifest.harness[harness].plugins[0].config.content.sessionsApi, false, harness);
  }
  assert.deepEqual(manifest.provides["memory@1"], { service: "hindsight", url: "http://127.0.0.1:{{options.ports.api}}" });
});

function dumpIn(dir: string, body = "PGDMP-rows"): string {
  const name = "hindsight-20261121-101010.dump";
  writeFileSync(join(dir, name), body);
  writeFileSync(join(dir, `${name}.sha256`), `${createHash("sha256").update(body).digest("hex")}  ${name}\n`);
  return name;
}

test("restore: the API alone stopped, the dump restored, the API started, healthy again", () => {
  const w = world();
  w.set("containers", "abox-hindsight", "abox-hindsight-db");
  w.set("running", "abox-hindsight", "abox-hindsight-db");
  w.set("healthy-after", "3");
  dumpIn(w.dumps);
  restoreFrom(w.io, w.dumps);
  assert.equal(readFileSync(join(w.dir, "restored"), "utf8"), "PGDMP-rows");
  const steps = w.log().filter((l) => !/container inspect|pg_isready/.test(l)).map((l) => l.split(" ").slice(0, 3).join(" "));
  assert.deepEqual(steps, ["docker stop --time", "docker exec abox-hindsight-db", "docker exec -i", "docker exec abox-hindsight-db",
    "docker exec abox-hindsight-db", "docker start abox-hindsight",
    "docker inspect --format", "docker inspect --format", "docker inspect --format"]);
  assert.ok(w.log().includes("docker stop --time 75 abox-hindsight"));
  assert.deepEqual(w.slept, [2000, 2000]);
  assert.match(w.said.at(-1) ?? "", /^restored .*hindsight-20261121-101010\.dump$/);

  // into a database of its own, which takes the place of Memory's in one transaction
  const [made, into, swapped, dropped] = w.log().filter((l) => l.startsWith("docker exec") && !l.includes("pg_isready"));
  assert.match(made ?? "", / -c DROP DATABASE IF EXISTS hindsight_next -c CREATE DATABASE hindsight_next$/);
  assert.match(into ?? "", / pg_restore -U hindsight -d hindsight_next --exit-on-error --no-owner$/);
  assert.match(swapped ?? "", / -c BEGIN; ALTER DATABASE hindsight RENAME TO hindsight_last; ALTER DATABASE hindsight_next RENAME TO hindsight; COMMIT$/);
  assert.match(dropped ?? "", / -c DROP DATABASE IF EXISTS hindsight_last$/);

  // a dump or a swap that fails: Memory's database stays, the half-made one goes, the API is back
  for (const env of [{ FAKE_RESTORE: "0" }, { FAKE_RENAME: "0" }]) {
    const failed = world(env);
    failed.set("containers", "abox-hindsight", "abox-hindsight-db");
    failed.set("running", "abox-hindsight", "abox-hindsight-db");
    dumpIn(failed.dumps);
    assert.throws(() => restoreFrom(failed.io, failed.dumps), /nothing was restored\. Memory is as it was/);
    assert.match(failed.log().at(-2) ?? "", / -c DROP DATABASE IF EXISTS hindsight_next$/);
    assert.equal(failed.log().at(-1), "docker start abox-hindsight");
    assert.equal(failed.log().some((l) => l.endsWith("DROP DATABASE IF EXISTS hindsight_last")), false);
  }

  // never healthy: the wait ends
  const slow = world();
  slow.set("containers", "abox-hindsight", "abox-hindsight-db");
  slow.set("running", "abox-hindsight-db");
  slow.set("healthy-after", "99");
  dumpIn(slow.dumps);
  assert.throws(() => restoreFrom(slow.io, slow.dumps, 10_000), /restored, but abox-hindsight is not healthy after 10 s \(starting\)/);

  // a bad checksum, no dump, no database: nothing stopped
  const name = dumpIn(w.dumps);
  writeFileSync(join(w.dumps, `${name}.sha256`), `${"0".repeat(64)}  ${name}\n`);
  assert.throws(() => restoreFrom(w.io, w.dumps), /the checksum of .* does not match/);
  const none = world();
  assert.throws(() => restoreFrom(none.io, none.dumps), /no hindsight-\*\.dump/);
  const nodb = world({ FAKE_READY: "0" });
  dumpIn(nodb.dumps);
  assert.throws(() => restoreFrom(nodb.io, nodb.dumps), /abox-hindsight-db is not running/);
  for (const x of [none, nodb]) {
    assert.equal(x.log().some((l) => /stop|pg_restore/.test(l)), false);
  }
});

test("a backup is a checked dump; a stopped database is nothing; a bad dump leaves nothing", async () => {
  const w = world({ FAKE_DUMP: "PGDMP-rows" });
  w.set("running", "abox-hindsight-db");
  assert.equal((await w.entry("backup", "backup", [w.dumps])).code, 0);
  const [name = "", sum = ""] = readdirSync(w.dumps).sort();
  assert.match(name, /^hindsight-\d{8}-\d{6}\.dump$/);
  assert.equal(sum, `${name}.sha256`);
  const hex = createHash("sha256").update("PGDMP-rows").digest("hex");
  assert.equal(readFileSync(join(w.dumps, sum), "utf8"), `${hex}  ${name}\n`);
  assert.equal(statSync(join(w.dumps, name)).mode & 0o777, 0o600);
  assert.ok(w.names().every((n) => n === "DOCKER_CONFIG (dir)"));
  assert.deepEqual(readdirSync(join(w.dir, "tmp")), []);

  const stopped = world();
  assert.equal((await stopped.entry("backup", "backup", [stopped.dumps])).code, 0);
  assert.deepEqual(readdirSync(stopped.dumps), []);
  assert.equal(stopped.log().some((l) => l.includes("pg_dump")), false);

  const bad = world({ FAKE_DUMP: "not a dump" });
  bad.set("running", "abox-hindsight-db");
  const r = await bad.entry("backup", "backup", [bad.dumps]);
  assert.equal(r.code, 1);
  assert.match(r.out, /hindsight: pg_dump did not write a custom-format archive/);
  assert.deepEqual(readdirSync(bad.dumps), []);
  assert.equal(existsSync(join(bad.dir, "restored")), false);
});
