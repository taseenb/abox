#!/usr/bin/env tsx
import { chmodSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { randomBytes } from "node:crypto";
import { parseArgs } from "node:util";

import { GRANT_TTL_SECONDS, hashToken } from "../src/web/auth.js";

/**
 * Development only (not shipped). Mints a login grant in the format `sudo abox web` writes (contract in
 * `runner/src/web/auth.ts`).
 */

interface MintedGrant {
  token: string;
  hash: string;
  exp: number;
  file: string;
}

export function mintGrant(dir: string, options: { now?: number; by?: string } = {}): MintedGrant {
  const now = options.now ?? Date.now();
  const token = randomBytes(32).toString("base64url");
  const hash = hashToken(token);
  const exp = Math.floor(now / 1000) + GRANT_TTL_SECONDS;
  mkdirSync(dir, { recursive: true, mode: 0o750 });
  for (const name of readdirSync(dir)) {
    if (!/^[0-9a-f]{64}$/.test(name)) continue;
    try {
      const old = JSON.parse(readFileSync(join(dir, name), "utf8")) as { exp?: unknown };
      if (typeof old.exp !== "number" || old.exp < now / 1000) rmSync(join(dir, name), { force: true });
    } catch {
      rmSync(join(dir, name), { force: true });
    }
  }
  const file = join(dir, hash);
  writeFileSync(file, `${JSON.stringify({ exp, at: new Date(now).toISOString(), by: options.by ?? process.env.USER ?? "dev" })}\n`, { mode: 0o640 });
  chmodSync(file, 0o640);
  return { token, hash, exp, file };
}

if (process.argv[1]?.endsWith("mint-grant.ts")) {
  const { values } = parseArgs({ options: { dir: { type: "string" }, origin: { type: "string" }, by: { type: "string" } } });
  const dir = resolve(values.dir ?? join(import.meta.dirname, "..", "..", "web", ".dev", "grants"));
  const origin = values.origin ?? "http://localhost:5173";
  const grant = mintGrant(dir, values.by ? { by: values.by } : {});
  // boxes for the header's list and Configuration › Boxes: one answers, one does not, one left its data behind
  const seen = Math.floor(Date.now() / 1000);
  const boxes = `&box=office-pc&boxes=old-pi:49383,office-pc:49381,vm-1:49382&seen=${seen}&off=old-pi&kept=lab-1,office-pc,old-pi&switch=49399/${"example-".repeat(3)}`;
  process.stdout.write(`${origin}/#grant=${grant.token}${boxes}\n`);
  process.stderr.write(`grant valid until ${new Date(grant.exp * 1000).toISOString()} (5 minutes), one use\n`);
}
