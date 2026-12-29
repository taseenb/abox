// The repo host (services.host in extension.json): it serves __CONTRACT__ on the socket systemd hands it (named
// __SLUG__), else on its first argument ({{provides.__CONTRACT__}}: /run/__ID__/contracts/__SLUG__.sock), through
// contracts/lib/listen.ts, and answers through contracts/lib/serve.ts (copies of abox's), as a stub: the repositories
// it knows are DATADIR/repos.json, its second argument (/var/lib/__ID__), and the changes (pull requests) the core
// opens are kept in DATADIR/changes.json. The code itself is served by a git server over HTTPS (agentd clones, fetches
// and pushes only an https:// remote with no user or password in it): `remote` answers the option remote_base, its
// third argument, with SLUG.git after it. Replace the files with your code host's API and keep the handlers' types:
// each operation's handler answers its type in contracts/__CONTRACT__/types.ts (RepoHost) and is served on the
// contract's route (REPO_HOST_OPERATIONS); npm run check checks the types, and test/host.test.ts checks the answers
// against the contract (npm test).
//
// repos.json: {"OWNER/NAME": {"default_branch": "main", "private": false, "files": {"README.md": "…"}}, …}, each
// repository's root files and their text (none: an empty repository, no commit yet).
//
// The stub holds no credential: `credential` answers an empty user and the password "none", which a git server that
// asks for none never reads (the contract wants a password that is not empty); a real host answers a short-lived one
// for each operation here (GitHub: an App's installation token).
//
// abox writes its unit, abox-__ID__-host.service: it runs as the extension's own account, which owns DATADIR (its state
// folder), in abox's sandbox, with no network but its socket (a real host declares services.host.network). It
// handles SIGTERM to end its calls and leave at once. At a path it makes the socket, mode 0666 (/run/__ID__, 0700,
// keeps everyone else out), and replaces the one its last run left.
import { existsSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { basename, join } from "node:path";
import { REPO_HOST_OPERATIONS } from "../contracts/__CONTRACT__/types.ts";
import type { Change, HostErrorBody, RepoFiles, RepoHost, RepoState } from "../contracts/__CONTRACT__/types.ts";
import { listen } from "../contracts/lib/listen.ts";
import { type Json, readJson, send } from "../contracts/lib/serve.ts";

const [socket, dataDir, remoteBase, ...rest] = process.argv.slice(2);
if (!socket || !dataDir || !remoteBase || rest.length > 0) {
  console.error("usage: node services/host.ts SOCKET DATADIR REMOTE_BASE");
  process.exit(2);
}
// agentd takes only an https:// remote with no user or password
let base: URL;
try {
  base = new URL(remoteBase.endsWith("/") ? remoteBase : `${remoteBase}/`);
} catch {
  base = new URL("invalid:");
}
if (base.protocol !== "https:" || base.username !== "" || base.password !== "" || base.search !== "" || base.hash !== "") {
  console.error(`remote_base ${JSON.stringify(remoteBase)} is not an https:// URL without a user, a password, a query or a fragment`);
  process.exit(2);
}
const reposFile = join(dataDir, "repos.json");
const changesFile = join(dataDir, "changes.json");
// who the host acts as, and the author of the agents' commits: the folder's name (the extension's id)
const login = basename(dataDir);

// a request that will not work again: repo-host@1's `refused` (404 for what is not there, 422 for a body it cannot take)
class Refused extends Error {
  status: number;
  constructor(message: string, status = 422) {
    super(message);
    this.status = status;
  }
}

interface Repo {
  default_branch?: string;
  private?: boolean;
  files?: Record<string, string>;
}

// a change as the stub keeps it: what the contract answers (Change), and its repository, title and text
interface Kept extends Change {
  base: string;
  ready: boolean;
  number: number;
  slug: string;
  title: string;
  body: string;
  updated_at: string;
}

function repos(): Record<string, Repo> {
  return existsSync(reposFile) ? (JSON.parse(readFileSync(reposFile, "utf8")) as Record<string, Repo>) : {};
}

function changes(): Kept[] {
  return existsSync(changesFile) ? (JSON.parse(readFileSync(changesFile, "utf8")) as { changes: Kept[] }).changes : [];
}

// keep: the changes, written beside and moved in (a crash never leaves half a file)
function keep(list: Kept[]): void {
  writeFileSync(`${changesFile}.tmp`, `${JSON.stringify({ changes: list }, null, 2)}\n`);
  renameSync(`${changesFile}.tmp`, changesFile);
}

// shown: a change as the contract answers it, without what the stub keeps for itself
function shown(c: Kept): Change {
  return { id: c.id, url: c.url, state: c.state, head: c.head, base: c.base, ready: c.ready, number: c.number, updated_at: c.updated_at };
}

function text(arg: Json | URLSearchParams, field: string): string {
  const v = arg instanceof URLSearchParams ? arg.get(field) : arg[field];
  if (typeof v !== "string" || v === "") throw new Refused(`${field} must be a string, not empty`);
  return v;
}

function changeOf(arg: Json | URLSearchParams): [Kept[], Kept] {
  const id = text(arg, "id");
  const list = changes();
  const c = list.find((x) => x.id === id);
  if (!c) throw new Refused(`no change ${JSON.stringify(id)}`, 404);
  return [list, c];
}

function repo(q: URLSearchParams): RepoState {
  const slug = text(q, "slug");
  const r = repos()[slug];
  if (!r) return { slug, exists: false, default_branch: null, can_push: false };
  return { slug, exists: true, default_branch: r.default_branch ?? "main", can_push: true, private: r.private === true };
}

function files(q: URLSearchParams): RepoFiles {
  const slug = text(q, "slug");
  const held = repos()[slug]?.files ?? {};
  const names = Object.keys(held).sort();
  const asked = q.getAll("names");
  return {
    empty: names.length === 0,
    root: names.map((name) => ({ name, type: "file" as const })),
    files: names.filter((n) => asked.includes(n)).map((name) => ({ name, text: held[name] ?? "" })),
  };
}

function draft(body: Json): Change {
  const slug = text(body, "slug");
  const head = text(body, "head");
  const list = changes();
  // an open change of the same head answers instead
  const open = list.find((c) => c.slug === slug && c.head === head && c.state === "open");
  if (open) return shown(open);
  const number = list.length + 1;
  const c: Kept = {
    id: `${slug}#${number}`, url: new URL(`${slug}/changes/${number}`, base).href, state: "open", head,
    base: text(body, "base"), ready: false, number, slug, title: text(body, "title"),
    body: typeof body.body === "string" ? body.body : "",
    updated_at: new Date().toISOString(),
  };
  keep([...list, c]);
  return shown(c);
}

// Each operation of RepoHost (types.ts), answering its type: the query's fields, a POST's body. access and account are
// optional: a host without them answers 404 (no route); the core then reads repo's can_push, and adds no person of this host's
type Handlers = {
  [K in Exclude<keyof typeof REPO_HOST_OPERATIONS, "access" | "account">]: (q: URLSearchParams, body: Json) => Awaited<ReturnType<RepoHost[K]>>;
};
const handlers: Handlers = {
  health: () => ({ status: "ok", auth: "token", login, author: { name: login, email: `${login}@localhost` }, unavailable: {} }),
  repos: () => ({
    repos: Object.entries(repos()).sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([slug, r]) => ({ slug, default_branch: r.default_branch ?? "main", can_push: true, private: r.private === true })),
    truncated: false,
  }),
  repo: (q) => repo(q),
  files: (q) => files(q),
  remote: (q) => ({ url: new URL(`${text(q, "slug")}.git`, base).href }),
  credential: () => ({ username: "", password: "none", expires_at: null }),
  changes: (q) => {
    const slug = text(q, "slug");
    const all = q.get("state") === "all";
    const branch = q.get("branch");
    const head = q.get("head");
    // since: those updated at or after it (the core's mark)
    const since = q.get("since") === null ? Number.NEGATIVE_INFINITY : Date.parse(q.get("since") ?? "");
    if (Number.isNaN(since)) throw new Refused("since must be a time (ISO 8601)");
    return {
      changes: changes()
        .filter((c) => c.slug === slug && (all || c.state === "open") && (branch === null || c.head.startsWith(branch)) && (head === null || c.head === head))
        .filter((c) => !(Date.parse(c.updated_at) < since))
        .map(shown),
    };
  },
  draft: (_, body) => draft(body),
  change: (q) => shown(changeOf(q)[1]),
  diff: (q) => {
    changeOf(q);
    return { diff: "" }; // the git server has the branches: a real host answers the change's diff
  },
  feedback: (q) => {
    changeOf(q);
    return { found: false, comments: [] }; // no review comments: a real host answers the thread before the item
  },
  checks: () => ({
    checks: [{ name: "repo host", level: "ok", text: `${Object.keys(repos()).length} repositories in ${reposFile}, served from ${base.href}` }],
  }),
};

// "METHOD /path" -> its handler, each on the contract's route (REPO_HOST_OPERATIONS)
const routes = new Map<string, (q: URLSearchParams, body: Json) => unknown>(
  Object.entries(handlers).map(([name, handle]) => [REPO_HOST_OPERATIONS[name as keyof Handlers].route.join(" "), handle]),
);

const server = createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://abox");
  try {
    const route = routes.get(`${req.method} ${url.pathname}`);
    if (!route) throw new Refused(`no route ${req.method} ${url.pathname}`, 404);
    // a JSON object of at most 1 MiB (serve.ts' bound)
    const body = await readJson(req);
    if (body === null) throw new Refused("the body is not a JSON object");
    send(res, 200, route(url.searchParams, body));
  } catch (e) {
    // repo-host@1's errors: refused (this request will not work again), else transient (ask again)
    const refused = e instanceof Refused || e instanceof SyntaxError;
    const answer: HostErrorBody = { error: e instanceof Error ? e.message : String(e), kind: refused ? "refused" : "transient" };
    send(res, e instanceof Refused ? e.status : refused ? 422 : 503, answer);
  }
});
const listening = await listen(server, "__SLUG__", socket);
console.log(`listening ${listening.at}`);
process.on("SIGTERM", () => {
  server.closeAllConnections();
  server.close(() => {
    listening.release();
    process.exit(0);
  });
});
