// The web server's allow-list of the admin helper's operations, written from the CLI's catalog (cli/internal/ops) by
// TestTheWebsAllowListIsTheCatalog, which fails when the two differ. Do not edit: run
// ABOX_GOLDEN_UPDATE=1 go test ./internal/ops/ in cli/.

export interface OpSpec {
  readonly write: boolean;
  readonly sensitive: boolean;
  readonly timeout_s: number;
  /** The longest answer read, in bytes (default: admin.ts's ANSWER_MAX_BYTES). */
  readonly answer_max_bytes?: number;
  /** Asked only by the web server's own route (the browser hand-off's callback), never by POST /api/ops. */
  readonly callback?: boolean;
  /** A browser hand-off: the web server keeps the answer and names this callback operation to finish it. */
  readonly handoff?: string;
  /** Two steps: "plan" (writes nothing, answers a digest), then "apply" with that digest. */
  readonly plan?: boolean;
  /** Seconds the web server reuses a read's answer, for any session. */
  readonly cache_s?: number;
  /** A streaming read: events until it ends, asked by GET /api/stream/<op> (POST with body), never by POST /api/ops. */
  readonly stream?: boolean;
  /** A stream asked by POST /api/stream/<op>, its arguments the request's JSON body (at most 64 KiB), never by GET. */
  readonly body?: boolean;
  /** The box's harness's admin tree: a harness's page may ask it, a write too (a core write is refused to any other page). */
  readonly harness?: boolean;
  /** A write on a provider by its id (args.id): a harness's page may ask it for its own subscription provider only. */
  readonly subscription?: boolean;
  /** abox's own web UI asks it, an extension's page never (it spends a model outside the run budgets). */
  readonly no_page?: boolean;
  /** A read of a harness by its id (args.id): only that harness's own page may ask it, beside abox's own web UI. */
  readonly own_harness?: boolean;
  /** An answer's proposal may name it: the web's Review of one asks it with X-Abox-Via: ask (its audit line says so). */
  readonly proposed?: boolean;
}

export const OPS: Readonly<Record<string, OpSpec>> = {
  "abox.ask_stream": { write: false, sensitive: false, timeout_s: 300, stream: true, body: true, no_page: true },
  "audit.list": { write: false, sensitive: false, timeout_s: 10 },
  "auth.set": { write: true, sensitive: true, timeout_s: 660 },
  "auth.status": { write: false, sensitive: false, timeout_s: 60 },
  "auth.test": { write: false, sensitive: false, timeout_s: 660 },
  "backup.status": { write: false, sensitive: false, timeout_s: 30, cache_s: 60 },
  "catalog.models": { write: false, sensitive: false, timeout_s: 240, answer_max_bytes: 16777216 },
  "config.backups": { write: false, sensitive: false, timeout_s: 60 },
  "config.deployed": { write: false, sensitive: false, timeout_s: 30, answer_max_bytes: 8388608 },
  "config.read": { write: false, sensitive: false, timeout_s: 60 },
  "config.replace": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "config.restore": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "config.state": { write: false, sensitive: false, timeout_s: 60, answer_max_bytes: 67108864 },
  "config.validate": { write: false, sensitive: false, timeout_s: 120 },
  "config.write": { write: true, sensitive: true, timeout_s: 900 },
  "doctor.report": { write: false, sensitive: false, timeout_s: 180 },
  "ext.add": { write: true, sensitive: true, timeout_s: 900, plan: true, proposed: true },
  "ext.backup": { write: true, sensitive: false, timeout_s: 900 },
  "ext.list": { write: false, sensitive: false, timeout_s: 60, answer_max_bytes: 16777216 },
  "ext.purge": { write: true, sensitive: true, timeout_s: 900 },
  "ext.remove": { write: true, sensitive: false, timeout_s: 900, plan: true },
  "ext.restore": { write: true, sensitive: true, timeout_s: 900 },
  "ext.stage": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "ext.status": { write: false, sensitive: false, timeout_s: 120 },
  "ext.update": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "harness.default": { write: true, sensitive: false, timeout_s: 900, plan: true, proposed: true },
  "harness.files_list": { write: false, sensitive: false, timeout_s: 60, harness: true },
  "harness.files_read": { write: false, sensitive: false, timeout_s: 60, harness: true },
  "harness.files_remove": { write: true, sensitive: true, timeout_s: 900, plan: true, harness: true },
  "harness.files_write": { write: true, sensitive: true, timeout_s: 900, plan: true, harness: true },
  "harness.show": { write: false, sensitive: false, timeout_s: 60 },
  "harness.signin": { write: false, sensitive: false, timeout_s: 60, own_harness: true },
  "harness.status": { write: false, sensitive: false, timeout_s: 180 },
  "journal.follow": { write: false, sensitive: false, timeout_s: 1500, stream: true },
  "journal.read": { write: false, sensitive: false, timeout_s: 30, answer_max_bytes: 8388608 },
  "limits.set": { write: true, sensitive: false, timeout_s: 900, plan: true },
  "logs.list": { write: false, sensitive: false, timeout_s: 30 },
  "logs.read": { write: false, sensitive: false, timeout_s: 30, answer_max_bytes: 4194304 },
  "model.set": { write: true, sensitive: false, timeout_s: 660, plan: true, proposed: true },
  "model.show": { write: false, sensitive: false, timeout_s: 60 },
  "people.add": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "people.list": { write: false, sensitive: false, timeout_s: 60 },
  "people.remove": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "projects.add": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "projects.list": { write: false, sensitive: false, timeout_s: 60 },
  "projects.remove": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "projects.rename": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "projects.set": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "prompts.backups": { write: false, sensitive: false, timeout_s: 60 },
  "prompts.keep": { write: true, sensitive: true, timeout_s: 900 },
  "prompts.list": { write: false, sensitive: false, timeout_s: 60 },
  "prompts.read": { write: false, sensitive: false, timeout_s: 60, answer_max_bytes: 4194304 },
  "prompts.reset": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "prompts.restore": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "prompts.write": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "provider.list": { write: false, sensitive: false, timeout_s: 60 },
  "provider.login": { write: true, sensitive: true, timeout_s: 660, subscription: true },
  "provider.logout": { write: true, sensitive: true, timeout_s: 300 },
  "provider.test": { write: false, sensitive: false, timeout_s: 660 },
  "repos.add": { write: true, sensitive: true, timeout_s: 1560, plan: true, proposed: true },
  "repos.candidates": { write: false, sensitive: false, timeout_s: 660 },
  "repos.host": { write: false, sensitive: false, timeout_s: 660 },
  "repos.inspect": { write: false, sensitive: false, timeout_s: 660 },
  "repos.list": { write: false, sensitive: false, timeout_s: 60 },
  "repos.remove": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "repos.set": { write: true, sensitive: true, timeout_s: 900, plan: true },
  "secret.import": { write: true, sensitive: true, timeout_s: 300, plan: true },
  "secret.list": { write: false, sensitive: false, timeout_s: 60 },
  "secret.put": { write: true, sensitive: true, timeout_s: 300 },
  "secret.remove": { write: true, sensitive: true, timeout_s: 300 },
  "skills.state": { write: false, sensitive: false, timeout_s: 60, answer_max_bytes: 16777216 },
  "skills.write": { write: true, sensitive: true, timeout_s: 120, proposed: true },
  "sources.skip": { write: true, sensitive: false, timeout_s: 15 },
  "standby.off": { write: true, sensitive: false, timeout_s: 10 },
  "standby.on": { write: true, sensitive: false, timeout_s: 10 },
  "task.decisions": { write: false, sensitive: false, timeout_s: 15 },
  "task.go": { write: true, sensitive: false, timeout_s: 15 },
  "task.handoff": { write: false, sensitive: false, timeout_s: 15 },
  "task.list": { write: false, sensitive: false, timeout_s: 15 },
  "task.pause": { write: true, sensitive: false, timeout_s: 15 },
  "task.resume": { write: true, sensitive: false, timeout_s: 15 },
  "task.retry": { write: true, sensitive: false, timeout_s: 15 },
  "task.show": { write: false, sensitive: false, timeout_s: 15 },
  "task.steer": { write: true, sensitive: false, timeout_s: 15 },
  "task.stop": { write: true, sensitive: false, timeout_s: 15 },
};
