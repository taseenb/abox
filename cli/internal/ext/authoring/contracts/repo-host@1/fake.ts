// repo-host@1's fake code host for consumers' fast tests, in memory, never GitHub, no dependencies:
// `node fake.ts SOCKET` (serves FIXTURE on a Unix socket, prints "listening SOCKET", stops on SIGTERM/SIGINT) or
// `import { fakeRepoHost }` in-process. Each request is journaled on stderr (a credential's password never). It checks
// no field: an unknown repository does not exist but has a remote and credentials; an unknown change is closed.
import { readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";

import { isMain, readJson, send } from "../lib/serve.ts";

type Json = Record<string, unknown>;

export interface FakeRepo {
  slug: string;
  default_branch: string;
  can_push: boolean;
  private?: boolean;
  /** Its root files and their texts (`files`). */
  files?: Record<string, string>;
  /** No commit yet: no root (`files`' `empty`). */
  empty?: boolean;
}

export interface FakeRepoList {
  repos: Array<{ slug: string; default_branch: string; can_push: boolean; private: boolean }>;
  truncated: boolean;
  notes?: string[];
}

export interface FakeRepoState {
  slug: string;
  exists: boolean;
  default_branch: string | null;
  can_push: boolean;
  private?: boolean;
}

export interface FakeRepoFiles {
  empty: boolean;
  root: Array<{ name: string; type: "file" | "dir" | "symlink" | "submodule" }>;
  files: Array<{ name: string; text: string }>;
}

export interface FakeVerdict {
  ok: boolean;
  why?: string;
}

/** `access`' answer (types.ts `RepoAccess`): `change` and `paths` only when asked. */
export interface FakeAccess {
  push: FakeVerdict;
  change?: FakeVerdict;
  /** Whether a change to the files asked can be pushed (revision 3). */
  paths?: FakeVerdict;
  login: string;
  /** The credential's kind, one lowercase word (`app`, `classic`, `fine-grained` are GitHub's). */
  kind: string;
  /** The credential as a sentence's subject (revision 2). */
  credential: string;
}

export interface FakeCheck {
  name: string;
  level: "ok" | "warn" | "fail";
  text: string;
  /** What the row is about (revision 2): the credential, or the access to `repo`. */
  about?: "credential" | "access";
  repo?: string;
}

/** The largest text `files` answers, in bytes (types.ts `FILE_TEXT_MAX`). */
export const FAKE_FILE_TEXT_MAX = 262_144;

export type FakeChangeState = "open" | "closed" | "merged";

/** A change (a pull request), the contract's (README.md, runner/src/contracts.ts `Change`). */
export interface FakeChange {
  id: string;
  url: string;
  state: FakeChangeState;
  head: string;
  ready?: boolean;
  base?: string;
  merged_at?: string | null;
  cross_repository?: boolean;
  /** When it last changed (`changes`' `since` keeps those at or after it; none: always kept). */
  updated_at?: string;
}

export interface FakeComment {
  author: string;
  at: string;
  body: string;
}

export interface FakeHealth {
  status: "ok";
  auth: string;
  login: string;
  author: { name: string; email: string };
  unavailable: Record<string, string>;
  words?: { change: string; changes: string; short?: string };
  protected?: string[];
}

/** Every route, and the method that serves it (runner/src/contracts.ts `REPO_HOST_OPERATIONS`). */
export const ROUTES: Record<string, string> = {
  "GET /health": "health",
  "GET /repos": "repos",
  "GET /repo": "repo",
  "GET /repo/files": "files",
  "GET /repo/access": "access",
  "GET /repo/remote": "remote",
  "POST /repo/credential": "credential",
  "GET /changes": "changes",
  "POST /changes": "draft",
  "GET /change": "change",
  "GET /change/diff": "diff",
  "GET /change/feedback": "feedback",
  "GET /checks": "checks",
  "GET /account": "account",
};

/** The query's names that are lists (types.ts: `files`' `names`, `access`' `paths`, `checks`' `repos` and `managed`). */
const LISTS: ReadonlySet<string> = new Set(["names", "paths", "repos", "managed"]);

export interface FakeRepoHostSeed {
  repos?: FakeRepo[];
  changes?: FakeChange[];
  diffs?: Record<string, string>;
  /** The review thread before an item, by `CHANGE BEFORE` (a change's id, a space, the item's). */
  feedback?: Record<string, FakeComment[]>;
  /** A repository's remote (default: https://git.example.invalid/SLUG.git). */
  remote?: (slug: string) => string;
  /** The clock of the credentials' expiry (default: Date.now). */
  now?: () => number;
  /** `health`'s fields but `status` (default: a personal access token's, `fake`, no repository unavailable, no words or protected paths). */
  health?: Partial<Omit<FakeHealth, "status">>;
  /** `repos`' `truncated` and `notes` (default: not truncated, no notes). */
  listing?: { truncated?: boolean; notes?: string[] };
  /** `checks`' rows, whatever it is asked (default: none). */
  checks?: FakeCheck[];
  /**
   * `access`' answer by repository (default: the repository's `can_push` for push and change, health's login, the kind
   * `classic`; one it does not hold, no push; `paths` follows push). `false`: a host without `access` (an older one), which refuses it as
   * the socket answers a route it does not serve, 404.
   */
  access?: false | Record<string, Partial<Omit<FakeAccess, "change"> & { change: FakeVerdict }>>;
  /** The accounts by handle in lower case; another handle is refused (default: 1001 for each). */
  accounts?: Record<string, string>;
}

export const CREDENTIAL_TTL_MS = 3_600_000;

/** The fake host; `calls` and `credentials` (never the password) record what it was asked. */
export function fakeRepoHost(seed: FakeRepoHostSeed = {}) {
  const repos = new Map<string, FakeRepo>((seed.repos ?? []).map((r) => [r.slug, { ...r }]));
  const changes = new Map<string, FakeChange>((seed.changes ?? []).map((c) => [c.id, structuredClone(c)]));
  const diffs = new Map<string, string>(Object.entries(seed.diffs ?? {}));
  const feedback = new Map<string, FakeComment[]>(Object.entries(seed.feedback ?? {}));
  const remote = seed.remote ?? ((slug: string) => `https://git.example.invalid/${slug}.git`);
  const now = seed.now ?? Date.now;
  const calls: Array<{ op: string; arg: Json }> = [];
  const credentials: Array<{ slug: string; use: "fetch" | "push"; renew?: true }> = [];
  let issued = 0;

  const note = (op: string, arg: object | undefined): void => void calls.push({ op, arg: { ...(arg ?? {}) } });
  const text = (v: unknown): string => (typeof v === "string" ? v : "");
  const list = (v: unknown): string[] => (Array.isArray(v) ? v.map(text) : typeof v === "string" ? [v] : []);
  const summary = (r: FakeRepo) => ({ slug: r.slug, default_branch: r.default_branch, can_push: r.can_push, private: r.private === true });
  const slugOf = (id: string): string => id.slice(0, Math.max(id.lastIndexOf("#"), 0));
  const next = (slug: string): number =>
    1 + Math.max(0, ...[...changes.keys()].filter((id) => slugOf(id) === slug).map((id) => Number(id.slice(slug.length + 1)) || 0));

  return {
    async health(): Promise<FakeHealth> {
      note("health", undefined);
      return structuredClone({
        status: "ok" as const,
        auth: "token",
        login: "fake",
        author: { name: "fake", email: "fake@example.invalid" },
        unavailable: {},
        ...seed.health,
      });
    },
    async repos(): Promise<FakeRepoList> {
      note("repos", undefined);
      const notes = seed.listing?.notes ?? [];
      return {
        repos: [...repos.values()].map(summary),
        truncated: seed.listing?.truncated === true,
        ...(notes.length > 0 ? { notes: [...notes] } : {}),
      };
    },
    async repo(query: { slug: string }): Promise<FakeRepoState> {
      note("repo", query);
      const r = repos.get(text(query?.slug));
      return r ? { ...summary(r), exists: true } : { slug: text(query?.slug), exists: false, default_branch: null, can_push: false };
    },
    async files(query: { slug: string; names?: string[] }): Promise<FakeRepoFiles> {
      note("files", query);
      const r = repos.get(text(query?.slug));
      if (!r || r.empty === true) return { empty: r?.empty === true, root: [], files: [] };
      const held = r.files ?? {};
      const root = Object.keys(held).sort().map((name) => ({ name, type: "file" as const }));
      const files = [...new Set(list(query?.names))]
        .filter((name) => Object.hasOwn(held, name) && Buffer.byteLength(held[name] ?? "") <= FAKE_FILE_TEXT_MAX)
        .map((name) => ({ name, text: held[name] ?? "" }));
      return { empty: false, root, files };
    },
    async access(query: { slug: string; change?: string; paths?: string[] }): Promise<FakeAccess> {
      note("access", query);
      if (seed.access === false) throw Object.assign(new Error("GET /repo/access is not an operation of this repo-host@1 provider"), { kind: "refused", status: 404 });
      const slug = text(query?.slug);
      const r = repos.get(slug);
      const push = r?.can_push === true;
      const why = r ? `Give fake write access to ${slug}.` : `The fake holds no repository ${slug}.`;
      const verdict: FakeVerdict = push ? { ok: true } : { ok: false, why };
      const given = seed.access?.[slug] ?? {};
      const asked = query?.change === "1" || query?.change === "true";
      const pushed = given.push ?? verdict;
      return structuredClone({
        push: pushed,
        ...(asked ? { change: given.change ?? verdict } : {}),
        ...(list(query?.paths).length > 0 ? { paths: given.paths ?? pushed } : {}),
        login: given.login ?? seed.health?.login ?? "fake",
        // the credential's kind and name: the App's when seeded as one (`health.auth: "app"`), else a classic token's
        kind: given.kind ?? (seed.health?.auth === "app" ? "app" : "classic"),
        credential: given.credential ?? (seed.health?.auth === "app" ? "The box's fake App" : "The box's token"),
      });
    },
    async remote(query: { slug: string }): Promise<{ url: string }> {
      note("remote", query);
      return { url: remote(text(query?.slug)) };
    },
    async credential(body: { slug: string; use: "fetch" | "push"; renew?: boolean }): Promise<{ username: string; password: string; expires_at: string }> {
      const use = body?.use === "push" ? "push" : "fetch";
      const asked: (typeof credentials)[number] = { slug: text(body?.slug), use, ...(body?.renew === true ? { renew: true as const } : {}) };
      note("credential", asked);
      credentials.push(asked);
      issued += 1;
      return { username: "x-access-token", password: `fake-${use}-credential-${issued}`, expires_at: new Date(now() + CREDENTIAL_TTL_MS).toISOString() };
    },
    async changes(query: { slug: string; state?: "open" | "all"; branch?: string; head?: string; since?: string }): Promise<{ changes: FakeChange[] }> {
      note("changes", query);
      const slug = text(query?.slug);
      const all = query?.state === "all";
      const since = query?.since === undefined ? Number.NEGATIVE_INFINITY : Date.parse(query.since);
      const found = [...changes.values()].filter(
        (c) =>
          slugOf(c.id) === slug &&
          (all || c.state === "open") &&
          (query?.branch === undefined || c.head.startsWith(query.branch)) &&
          (query?.head === undefined || c.head === query.head) &&
          (c.updated_at === undefined || !(Date.parse(c.updated_at) < since)),
      );
      return { changes: found.map((c) => structuredClone(c)) };
    },
    async draft(body: { slug: string; head: string; base: string; title: string; body: string }): Promise<FakeChange> {
      note("draft", body);
      const slug = text(body?.slug);
      const head = text(body?.head);
      const open = [...changes.values()].find((c) => slugOf(c.id) === slug && c.head === head && c.state === "open");
      if (open) return structuredClone(open);
      const id = `${slug}#${next(slug)}`;
      const change: FakeChange = { id, url: `https://example.invalid/${slug}/changes/${id.slice(slug.length + 1)}`, state: "open",
        head, base: text(body?.base), ready: false, updated_at: new Date(now()).toISOString() };
      changes.set(id, change);
      return structuredClone(change);
    },
    async change(query: { id: string }): Promise<FakeChange> {
      note("change", query);
      const c = changes.get(text(query?.id));
      return c ? structuredClone(c) : { id: text(query?.id), url: "", state: "closed", head: "" };
    },
    async diff(query: { id: string }): Promise<{ diff: string }> {
      note("diff", query);
      return { diff: diffs.get(text(query?.id)) ?? "" };
    },
    async feedback(query: { id: string; before: string }): Promise<{ found: boolean; comments: FakeComment[] }> {
      note("feedback", query);
      const thread = feedback.get(`${text(query?.id)} ${text(query?.before)}`);
      return { found: thread !== undefined, comments: structuredClone(thread ?? []) };
    },
    async checks(query: { repos?: string[]; managed?: string[] }): Promise<{ checks: FakeCheck[] }> {
      note("checks", query);
      return { checks: structuredClone(seed.checks ?? []) };
    },
    async account(query: { handle: string }): Promise<{ account: string }> {
      note("account", query);
      const account = seed.accounts === undefined ? "1001" : seed.accounts[text(query?.handle).toLowerCase()];
      if (account === undefined) throw Object.assign(new Error(`The fake has no account ${text(query?.handle)}.`), { kind: "refused", status: 403 });
      return { account };
    },
    heldRepos: repos,
    heldChanges: changes,
    calls,
    credentials,
  };
}

export const FIXTURE: Required<Omit<FakeRepoHostSeed, "remote" | "now" | "health" | "listing" | "checks" | "access" | "accounts">> = {
  repos: [{ slug: "acme/web", default_branch: "main", can_push: true, private: false, files: { "package.json": '{"scripts":{"test":"node --test"}}\n' } }],
  changes: [
    {
      id: "acme/web#2",
      url: "https://example.invalid/acme/web/changes/2",
      state: "open",
      head: "agent/issue-1-readme",
      base: "main",
      ready: false,
      merged_at: null,
      cross_repository: false,
    },
  ],
  diffs: { "acme/web#2": "diff --git a/README.md b/README.md\n-npm i -g web\n+npm i -D web\n" },
  feedback: {},
};

/** A GET's query as its argument: `LISTS`' names are lists (one given once is a list of one), the others one string. */
function queryOf(params: URLSearchParams): Json {
  const arg: Json = {};
  for (const name of new Set(params.keys())) arg[name] = LISTS.has(name) ? params.getAll(name) : params.get(name);
  return arg;
}

function serve(socket: string): void {
  const contract = JSON.parse(readFileSync(join(import.meta.dirname, "contract.json"), "utf8")) as {
    operations: Record<string, Array<[string, string]>>;
  };
  const drift = Object.values(contract.operations).flat().map(([m, p]) => `${m} ${p}`).filter((r) => !(r in ROUTES));
  if (drift.length > 0) {
    process.stderr.write(`fake.ts serves no ${drift.join(", ")} of contract.json\n`);
    process.exit(1);
  }
  const host = fakeRepoHost(FIXTURE) as unknown as Record<string, (arg?: Json) => Promise<unknown>>;
  rmSync(socket, { force: true });
  const server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://repo-host");
      const method = ROUTES[`${req.method} ${url.pathname}`];
      let status = 404;
      let answer: unknown = { error: `${req.method} ${url.pathname} is not an operation of repo-host@1` };
      if (method) {
        const arg: Json | null = req.method === "GET" ? queryOf(url.searchParams) : await readJson(req);
        if (arg === null) [status, answer] = [422, { error: "the body is not a JSON object", kind: "refused" }];
        else [status, answer] = [200, await host[method]?.(arg)];
      }
      send(res, status, answer);
      process.stderr.write(`${req.method} ${req.url} ${status}\n`);
    })().catch((e: unknown) => send(res, 500, { error: String(e), kind: "transient" }));
  });
  server.listen(socket, () => process.stdout.write(`listening ${socket}\n`));
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      server.closeAllConnections();
      server.close(() => process.exit(0));
    });
  }
}

/** Run as `node fake.ts SOCKET` (through a link too); imported, it only exports. */
if (isMain(import.meta.url)) {
  const socket = process.argv[2];
  if (!socket || process.argv.length > 3) {
    process.stderr.write("usage: node fake.ts SOCKET\n");
    process.exit(2);
  }
  serve(socket);
}
