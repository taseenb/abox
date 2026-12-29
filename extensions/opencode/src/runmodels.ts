// A run's override for the sessions its lead starts: OpenCode's agent files pin the subagents' model, so the lead's
// session and model are recorded beside OpenCode's database and the plugin (config/abox-repo-env.js) gives that model
// to each `subagent` call of that session. No configuration is written; the newest entries are kept. The agents can
// rewrite the file (they share the account with the service and OpenCode), as they can name a model in their own
// `subagent` call (docs/security.md, the agents' account).
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";

const RUN_MODELS = "abox-run-models.json";
const KEPT = 256;

/** The file beside the service's OPENCODE_DB (the plugin finds it the same way); null without one. */
export function runModelsFile(env: Record<string, string | undefined> = process.env): string | null {
  const db = env.OPENCODE_DB;
  return db ? join(dirname(db), RUN_MODELS) : null;
}

export function readRunModels(file: string): Record<string, string> {
  try {
    const parsed = JSON.parse(readFileSync(file, "utf8")) as unknown;
    if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return Object.fromEntries(Object.entries(parsed).filter(([, v]) => typeof v === "string")) as Record<string, string>;
  } catch {
    return {};
  }
}

/** Records `session` → `model` (the newest last), atomically. */
export function recordRunModel(file: string, session: string, model: string): void {
  const entries = Object.entries(readRunModels(file)).filter(([id]) => id !== session);
  entries.push([session, model]);
  mkdirSync(dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, JSON.stringify(Object.fromEntries(entries.slice(-KEPT))), { mode: 0o600 });
  renameSync(tmp, file);
}

/** The references whose model has a cost row of 0 (unpriced runs); a model with no cost row is not unpriced. */
export function unpricedRefs(listed: unknown, refs: readonly string[]): string[] {
  const data = (listed as { data?: unknown })?.data;
  const models = Array.isArray(data) ? (data as Array<Record<string, unknown>>) : [];
  const out: string[] = [];
  for (const ref of new Set(refs)) {
    const base = ref.split("#")[0] ?? "";
    const at = base.indexOf("/");
    if (at <= 0) continue;
    const entry = models.find((m) => m?.providerID === base.slice(0, at) && (m?.id === base.slice(at + 1) || m?.modelID === base.slice(at + 1)));
    if (!entry) continue;
    const cost = (Array.isArray(entry.cost) ? entry.cost[0] : entry.cost) as Record<string, unknown> | undefined;
    if (cost === undefined || cost === null || typeof cost !== "object") continue;
    if (!(Number(cost.input) > 0) && !(Number(cost.output) > 0)) out.push(ref);
  }
  return out;
}
