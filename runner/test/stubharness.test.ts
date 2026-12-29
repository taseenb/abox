// The stub third harness's payload: runner/test/fixtures/stubharness/server.ts serves agent-harness@1
// under the stub's name (its manifest: cli/internal/ext/testdata/stubharness). The contract's own check passes it, and
// its health names it, not a harness the core knows.
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

const CHECK = join(import.meta.dirname, "..", "..", "contracts", "agent-harness@1", "check.ts");
const SERVER = join(import.meta.dirname, "fixtures", "stubharness", "server.ts");
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };

async function startStub(t: TestContext): Promise<string> {
  const dir = mkdtempSync("/tmp/abox-stubh-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const socket = join(dir, "stubharness.sock");
  const stub = spawn(process.execPath, [SERVER, socket], { env: ENV, stdio: ["ignore", "pipe", "pipe"] });
  t.after(() => void stub.kill("SIGKILL"));
  await new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("the stub did not listen within 5 s")), 5000);
    stub.stdout.on("data", (c: Buffer) => {
      if (/listening /.test(c.toString())) {
        clearTimeout(timer);
        resolve();
      }
    });
  });
  return socket;
}

function health(socket: string): Promise<Record<string, unknown>> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, method: "GET", path: "/health" }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => resolve(JSON.parse(Buffer.concat(chunks).toString("utf8")) as Record<string, unknown>));
    });
    req.on("error", reject);
    req.end();
  });
}

test("the stub harness serves agent-harness@1 under its own name", async (t) => {
  const socket = await startStub(t);
  const got = await new Promise<{ code: number; out: string }>((resolve) => {
    execFile(process.execPath, [CHECK, socket], { env: ENV, timeout: 20_000 }, (e, out) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out }));
  });
  assert.equal(got.code, 0, got.out);
  const h = await health(socket);
  assert.equal(h.harness, "stubharness");
  assert.equal(h.version, "0.0.1");
});
