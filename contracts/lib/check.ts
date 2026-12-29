// What every contract's conformance check (NAME@MAJOR/check.ts) shares: its contract.json, the rule that each route has a
// question, one request to a provider, its answer read, and the end of the run. Node's own modules only: an author's tree
// gets this file beside its contract's check.ts.
import { readFileSync } from "node:fs";
import { type IncomingMessage, request } from "node:http";
import { join } from "node:path";

export type Json = Record<string, unknown>;
export type Route = [string, string];

export interface Contract {
  name: string;
  operations: Record<string, Route[]>;
  /** The operations a provider may lack (one built for an older revision): it answers their routes 404. */
  optional?: string[];
}

export interface Answer {
  status: number;
  text: string;
  /** Its content type, "" for none. */
  type: string;
}

export const isObject = (v: unknown): v is Json => v !== null && typeof v === "object" && !Array.isArray(v);

/** `dir`'s contract.json. */
export const contractIn = (dir: string): Contract => JSON.parse(readFileSync(join(dir, "contract.json"), "utf8")) as Contract;

const key = ([method, path]: Route): string => `${method} ${path}`;

/** The first route of `contract` that `asked` lacks, or the reverse, as a sentence; "" when they agree. */
export function drift(contract: Contract, asked: Route[]): string {
  const questions = new Set(asked.map(key));
  for (const [op, routes] of Object.entries(contract.operations)) {
    for (const r of routes) if (!questions.has(key(r))) return `${op}: check.ts has no question for ${key(r)} of contract.json`;
  }
  const routes = new Set(Object.values(contract.operations).flat().map(key));
  for (const r of asked) if (!routes.has(key(r))) return `check.ts asks ${key(r)}, not a route of contract.json`;
  return "";
}

export function operationOf(contract: Contract, route: Route): string {
  return Object.entries(contract.operations).find(([, routes]) => routes.some((r) => key(r) === key(route)))?.[0] ?? "?";
}

/** One request to a provider, on its socket (a path) or at its URL. */
export function ask(provider: string | URL, method: string, path: string, body: Json | undefined, seconds: number): Promise<Answer> {
  return new Promise((resolve, reject) => {
    const data = body === undefined ? undefined : JSON.stringify(body);
    const headers: Record<string, string | number> = typeof provider === "string" ? { Host: "abox" } : {};
    if (data !== undefined) {
      headers["Content-Type"] = "application/json";
      headers["Content-Length"] = Buffer.byteLength(data);
    }
    const take = (res: IncomingMessage): void => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => resolve({
        status: res.statusCode ?? 0, text: Buffer.concat(chunks).toString("utf8"), type: String(res.headers["content-type"] ?? ""),
      }));
      res.on("error", reject);
    };
    const req = typeof provider === "string" ? request({ socketPath: provider, method, path, headers }, take)
      : request(new URL(path, provider), { method, headers }, take);
    req.setTimeout(seconds * 1000, () => req.destroy(new Error(`no answer within ${seconds} seconds`)));
    req.on("error", reject);
    req.end(data);
  });
}

/** An answer's JSON object, or why it is none (`shown`: its text as a message may repeat it). */
export function objectOf(text: string, shown: string = text.slice(0, 200)): Json | string {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return `the answer is not JSON: ${shown}`;
  }
  return isObject(parsed) ? parsed : "the answer is not a JSON object";
}

/** Exits 2 with the command's usage. */
export function usage(text: string): never {
  process.stderr.write(`usage: node check.ts ${text}\n`);
  process.exit(2);
}

/** Ends the run: `wrong`, the first mismatch, on stderr with exit 1; else the ok line, which names the `lacking` operations. */
export function finish(contract: Contract, wrong: string, operations: number, lacking: Iterable<string> = []): void {
  if (wrong) {
    process.stderr.write(`${contract.name} check: ${wrong}\n`);
    process.exit(1);
  }
  const without = [...lacking].map((op) => `, without the optional ${op}`).join("");
  process.stdout.write(`ok ${contract.name}: ${operations} operations${without}\n`);
}
