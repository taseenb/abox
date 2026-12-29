// contracts/lib/serve.ts: the envelope the fakes and the providers answer with, written once. A body
// is read with a bound and taken only as a JSON object; an answer is JSON with its length, the secrets masked; a module
// knows it was run (through a link too) from being imported; an exit waits for standard output.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { createServer, request, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join, relative, sep } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

import { BODY_MAX_BYTES, MASKED, answerText, jsonObject, readBody, readJson, send } from "../../contracts/lib/serve.ts";

const ROOT = join(import.meta.dirname, "..", "..");
const SERVE = join(ROOT, "contracts", "lib", "serve.ts");

/** One request to a server that answers with `handle`; the answer's status, headers and body. */
async function exchange(
  handle: Parameters<typeof createServer>[1],
  body: string,
): Promise<{ status: number; type: string | undefined; length: string | undefined; text: string }> {
  const server: Server = createServer(handle);
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address() as AddressInfo;
  try {
    return await new Promise((resolve, reject) => {
      const req = request({ host: "127.0.0.1", port, method: "POST", path: "/" }, (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (c: Buffer) => chunks.push(c));
        res.on("end", () =>
          resolve({
            status: res.statusCode ?? 0,
            type: res.headers["content-type"],
            length: res.headers["content-length"],
            text: Buffer.concat(chunks).toString("utf8"),
          }),
        );
      });
      req.on("error", reject);
      req.end(body);
    });
  } finally {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  }
}

test("a body is a JSON object, {} when empty; null when it does not parse, is not an object, or is over the bound", async () => {
  assert.deepEqual(jsonObject(""), {});
  assert.deepEqual(jsonObject('{"a":1}'), { a: 1 });
  for (const text of ["[]", "null", "1", '"x"', "{"]) assert.equal(jsonObject(text), null, text);
  const read = (body: string, max?: number) =>
    exchange((req, res) => {
      void readJson(req, max).then((arg) => send(res, 200, { arg }));
    }, body);
  assert.deepEqual(JSON.parse((await read('  {"ok":true}\n')).text), { arg: { ok: true } });
  assert.deepEqual(JSON.parse((await read("")).text), { arg: {} });
  assert.deepEqual(JSON.parse((await read("[1]")).text), { arg: null });
  assert.deepEqual(JSON.parse((await read(JSON.stringify({ pad: "x".repeat(64) }), 32)).text), { arg: null });
  // the default bound is a MiB: just over it is refused, as text too
  const over = `"${"x".repeat(BODY_MAX_BYTES)}"`;
  const text = await exchange((req, res) => {
    void readBody(req).then((got) => send(res, 200, { got: got === null ? null : got.length }));
  }, over);
  assert.deepEqual(JSON.parse(text.text), { got: null });
});

test("an answer is JSON with its length, nothing as {}, each secret of 8 or more characters masked", async () => {
  const secret = "s3cret-password";
  const got = await exchange((_req, res) => send(res, 201, { said: `the password is ${secret}`, short: "abc" }, [secret, "abc"]), "");
  assert.equal(got.status, 201);
  assert.equal(got.type, "application/json");
  assert.equal(got.length, String(Buffer.byteLength(got.text)));
  assert.deepEqual(JSON.parse(got.text), { said: `the password is ${MASKED}`, short: "abc" });
  assert.equal(answerText(undefined), "{}");
  assert.equal(answerText({ é: "ü" }), '{"é":"ü"}');
  // a secret JSON escapes (a PEM key's newlines, a quote, a backslash) is masked in its escaped form too
  const pem = '-----BEGIN KEY-----\nab"cd\\ef\n-----END KEY-----';
  const masked = answerText({ key: pem, said: `the key is ${pem}.` }, [pem]);
  assert.ok(!masked.includes("BEGIN KEY") && !masked.includes("ab\\\"cd"), masked);
  assert.deepEqual(JSON.parse(masked), { key: MASKED, said: `the key is ${MASKED}.` });
});

test("isMain is true run, through a link too, and false imported; exitAfterFlush exits once standard output is out", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-serve-"));
  try {
    const main = join(dir, "main.ts");
    // a large write to a pipe: process.exit right after it would cut it short where writes are asynchronous
    writeFileSync(
      main,
      `import { exitAfterFlush, isMain } from ${JSON.stringify(pathToFileURL(SERVE).href)};\n` +
        `export const ran = isMain(import.meta.url);\n` +
        `if (ran) { process.stdout.write("x".repeat(1 << 20)); process.stdout.write("\\nmain\\n"); exitAfterFlush(3); }\n`,
    );
    const link = join(dir, "link.ts");
    symlinkSync(main, link);
    const importer = join(dir, "importer.ts");
    writeFileSync(importer, `import { ran } from "./main.ts";\nprocess.stdout.write(ran ? "ran" : "imported");\n`);
    for (const entry of [main, link]) {
      const run = spawnSync(process.execPath, [entry], { encoding: "utf8", maxBuffer: 4 << 20 });
      assert.equal(run.status, 3, run.stderr);
      assert.equal(run.stdout.length, (1 << 20) + "\nmain\n".length);
      assert.ok(run.stdout.endsWith("\nmain\n"));
    }
    const imported = spawnSync(process.execPath, [importer], { encoding: "utf8" });
    assert.equal(imported.stdout, "imported", imported.stderr);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

/** The files of `dir`, its kit (`contracts/` under an extension) and node_modules left out. */
function sources(dir: string, kit: boolean): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const at = join(dir, entry.name);
    if (entry.isDirectory()) return entry.name === "node_modules" || (kit && entry.name === "contracts") ? [] : sources(at, false);
    return /\.(ts|mjs|js)$/.test(entry.name) ? [at] : [];
  });
}

// the envelope's own lines: a fake or a provider that writes one again has a copy of serve.ts to keep in step
const ENVELOPE: ReadonlyArray<[string, RegExp]> = [
  ["a body reader", /for await \(const \w+ of req\)/],
  ["a body reader", /\breq\.on\("data"/],
  ["an answer", /"Content-Length": Buffer\.byteLength\(/],
  ["isMain", /realpathSync\(process\.argv\[1\]\)/],
  ["exitAfterFlush", /process\.stdout\.write\("", \(\) => process\.exit\(/],
];

test("the envelope is written once: no contract's fake, no extension and no ext init template writes its own (contracts/lib/serve.ts)", () => {
  const files = [
    ...sources(join(ROOT, "contracts"), false).filter((file) => file !== SERVE),
    ...readdirSync(join(ROOT, "extensions"), { withFileTypes: true })
      .filter((entry) => entry.isDirectory())
      // an extension's test/ holds fakes of GitHub's API and the like, not an envelope of a contract
      .flatMap((entry) => sources(join(ROOT, "extensions", entry.name), true).filter((file) => !file.startsWith(join(ROOT, "extensions", entry.name, "test") + sep))),
    // ext init's templates (their contracts/ is the registry's copy, serve.ts too)
    ...sources(join(ROOT, "cli", "internal", "ext", "authoring"), true),
  ];
  assert.ok(files.some((file) => file.endsWith(join("github", "src", "serve", "serve.ts"))), "the walk reaches github's serving");
  assert.ok(files.some((file) => file.endsWith(join("repo-host@1", "tree", "services", "host.ts"))), "the walk reaches a template's service");
  const copies = files.flatMap((file) => {
    const text = readFileSync(file, "utf8");
    return ENVELOPE.filter(([, line]) => line.test(text)).map(([what]) => `${relative(ROOT, file)}: ${what}`);
  });
  assert.deepEqual(copies, [], "import it from the kit's lib/serve.ts instead");
});
