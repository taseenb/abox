import type { AroundPaths } from "../observe/around.js";
import { pagesOf } from "../extensions.js";
import { health, type HealthDeps } from "../observe/health.js";
import { BadQuery, QUERY_CHARS, type Index } from "../observe/index.js";
import { boxMeta, live, overview, OVERVIEW_DAYS_DEFAULT, OVERVIEW_DAYS_MAX } from "../observe/overview.js";
import { resolveRun } from "../observe/run-id.js";
import { stats } from "../observe/stats.js";
import type { BoxIdentity, MetaView, RunsQuery } from "../observe/types.js";
import { SAFE_NAME } from "../util.js";

/**
 * Every route maps a request to one call into `observe/`. All routes are GET (the writes are server.ts's):
 * nothing here changes anything.
 */

export interface ApiDeps {
  index: Index;
  stateDir: string;
  configPath: string;
  /** The extensions' summary (`{Etc}/extensions.json`): their pages. */
  extensionsPath: string;
  /** Where the box's requests and sessions are told; a test's and the example data's own. */
  around?: AroundPaths;
  healthDeps: Omit<HealthDeps, "stateDir" | "configPath">;
  now?: () => number;
}

interface ServerInfo {
  version: string;
  port: number;
  box: BoxIdentity;
}

interface ApiResult {
  status: number;
  body: unknown;
}

const WORD_MAX = 300;
const INT_MAX = 2 ** 31;

const fail = (status: number, error: string): ApiResult => ({ status, body: { error } });

function text(query: URLSearchParams, name: string, max = WORD_MAX): string | undefined {
  const value = query.get(name);
  if (value === null || value === "") return undefined;
  if (value.length > max) throw new BadQuery(`${name} is too long`);
  return value;
}

function integer(query: URLSearchParams, name: string, min: number, max: number): number | undefined {
  const value = query.get(name);
  if (value === null || value === "") return undefined;
  if (!/^-?[0-9]{1,12}$/.test(value)) throw new BadQuery(`${name} must be an integer`);
  const number = Number(value);
  if (number < min || number > max) throw new BadQuery(`${name} must be from ${min} to ${max}`);
  return number;
}

const limitOf = (query: URLSearchParams): number | undefined => integer(query, "limit", 1, Number.MAX_SAFE_INTEGER);

function runIdOf(segment: string): string | null {
  const id = decodeURIComponent(segment);
  return SAFE_NAME.test(id) ? id : null;
}

/**
 * The run a path names: a full id, or its last 8 hex digits when one run ends with them. None is 404;
 * several are 409 with the matches, as `abox history` words them.
 */
function runOf(index: Index, segment: string): string | ApiResult {
  const id = runIdOf(segment);
  const ids = id === null ? [] : resolveRun(index, id);
  if (ids.length === 0) return fail(404, "no such run");
  if (ids.length > 1) return { status: 409, body: { error: `${id} matches ${ids.length} runs: ${ids.join(", ")}. Name the full id`, matches: ids } };
  return ids[0] as string;
}

export async function handleApi(deps: ApiDeps, info: ServerInfo, pathname: string, query: URLSearchParams): Promise<ApiResult> {
  try {
    const now = deps.now ?? Date.now;
    switch (pathname) {
      case "/api/health":
        return { status: 200, body: await health({ ...deps.healthDeps, stateDir: deps.stateDir, configPath: deps.configPath, now }) };
      case "/api/overview":
        return {
          status: 200,
          body: overview({ index: deps.index, stateDir: deps.stateDir, configPath: deps.configPath, now }, integer(query, "days", 1, OVERVIEW_DAYS_MAX) ?? OVERVIEW_DAYS_DEFAULT),
        };
      case "/api/stats":
        return { status: 200, body: stats(deps.index, { by: text(query, "by"), from: text(query, "from"), to: text(query, "to"), repo: text(query, "repo") }, now()) };
      case "/api/runs": {
        const kind = text(query, "kind");
        if (kind !== undefined && kind !== "run" && kind !== "correction") throw new BadQuery("kind must be run or correction");
        const request: RunsQuery = {
          repo: text(query, "repo"),
          project: text(query, "project"),
          thread: text(query, "thread"),
          outcome: text(query, "outcome"),
          kind,
          from: text(query, "from"),
          to: text(query, "to"),
          q: text(query, "q", QUERY_CHARS),
          sort: text(query, "sort") as RunsQuery["sort"],
          cursor: text(query, "cursor"),
          limit: limitOf(query),
        };
        return { status: 200, body: deps.index.runs(request) };
      }
      case "/api/search": {
        const q = text(query, "q", QUERY_CHARS);
        if (q === undefined) throw new BadQuery("q is required");
        return { status: 200, body: deps.index.search({ q, repo: text(query, "repo"), kind: text(query, "kind"), cursor: text(query, "cursor"), limit: limitOf(query) }) };
      }
      case "/api/live": {
        const run = text(query, "run");
        if (run !== undefined && !SAFE_NAME.test(run)) throw new BadQuery("run is not a run id");
        return { status: 200, body: live({ index: deps.index, stateDir: deps.stateDir, around: deps.around }, run ?? null, integer(query, "after", 0, INT_MAX) ?? 0) };
      }
      case "/api/meta": {
        const meta: MetaView = { version: info.version, port: info.port, box: info.box, ...boxMeta({ index: deps.index, configPath: deps.configPath }), pages: pagesOf(deps.extensionsPath) };
        return { status: 200, body: meta };
      }
    }

    const detail = /^\/api\/runs\/([^/]+)$/.exec(pathname);
    if (detail) {
      const id = runOf(deps.index, detail[1] as string);
      if (typeof id !== "string") return id;
      const run = deps.index.detail(id);
      return run === null ? fail(404, "no such run") : { status: 200, body: run };
    }
    const trail = /^\/api\/runs\/([^/]+)\/trail$/.exec(pathname);
    if (trail) {
      const id = runOf(deps.index, trail[1] as string);
      if (typeof id !== "string") return id;
      const page = deps.index.trail(id, { session: text(query, "session"), kind: text(query, "kind"), q: text(query, "q", QUERY_CHARS), cursor: text(query, "cursor"), limit: limitOf(query) });
      return page === null ? fail(404, "no such run") : { status: 200, body: page };
    }
    const diff = /^\/api\/runs\/([^/]+)\/diff$/.exec(pathname);
    if (diff) {
      const id = runOf(deps.index, diff[1] as string);
      if (typeof id !== "string") return id;
      const view = deps.index.diff(id);
      return view === null ? fail(404, "no such run") : { status: 200, body: view };
    }
    return fail(404, "no such endpoint");
  } catch (error) {
    if (error instanceof BadQuery) return fail(400, error.message);
    if (error instanceof URIError) return fail(400, "bad path");
    throw error;
  }
}
