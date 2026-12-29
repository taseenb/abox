import { vi } from "vitest";

import type { HealthView, LiveView, MetaView, OpBackupStatus } from "@api/types";

import { overview } from "./test-data";


export const HEALTH: HealthView = {
  generated_at: "2026-11-10T12:00:00Z",
  units: [
    { name: "abox-agentd.service", active_state: "active", sub_state: "running", since: "2026-11-10T08:00:00Z" },
    { name: "abox-web.service", active_state: "active", sub_state: "running", since: "2026-11-10T08:00:05Z" },
  ],
  paused: false,
  agentd: { state: "idle", heartbeat: "2026-11-10T11:59:55Z", heartbeat_age_s: 5, runs: [], error: null },
  queue_len: 2,
  rate_limit: null,
  server: { url: "http://127.0.0.1:49380", version: "2.4.0", pid: 4242 },
  disk: { free_bytes: 40 * 1024 ** 3, total_bytes: 100 * 1024 ** 3 },
  trails: { files: 12, bytes: 5 * 1024 * 1024, errors: 0, max_bytes: 100 * 1024 * 1024, oldest: "2026-10-12T03:00:00Z" },
  models: { main: "deepseek/deepseek-flash", small: "deepseek/deepseek-flash" },
  model_problem: null,
  unpriced_models: [],
  warnings: [],
};

export const META: MetaView = {
  version: "1.2.0-dev",
  port: 49381,
  box: { hostname: "abox-my-box", install_id: "0b1c2d3e" },
  retention: { trail_retention_days: 30, trail_max_mb: 100 },
  index: { version: 1, runs: 10, trail_records: 100, rebuilt: false },
  pages: [],
};

export const BACKUP: OpBackupStatus = {
  scheduled: true,
  dir: "/var/backups/abox",
  last: { name: "abox-20261110T033400Z.tar.gz", at: "2026-11-10T03:34:00Z", age_h: 8, bytes: 1_770_000, parts: ["abox/admin", "abox/opencode", "credentials", "ext/hindsight"] },
};

/** The github provider's words, as agentd's status says them (the fixtures are the default host's). */
export const GITHUB_LIVE_WORDS: NonNullable<LiveView["words"]> = {
  sources: { github: { thread: "issue", threads: "issues" } },
  host: { change: "pull request", changes: "pull requests", short: "PR" },
};

/** Another provider's words: a source of tickets, a host of merge requests. */
export const OTHER_LIVE_WORDS: NonNullable<LiveView["words"]> = {
  sources: { forge: { thread: "ticket", threads: "tickets" } },
  host: { change: "merge request", changes: "merge requests", short: "MR" },
};

export const IDLE: LiveView = { runs: [], slots: 4, queue: [], records: [], after: 0, updated_at: "2026-11-10T11:59:55Z", words: GITHUB_LIVE_WORDS };

export const json = (status: number, body: unknown, headers: Record<string, string> = {}): Response =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

/** A stream's answer as the runner writes it (`retry:` first, then each `[name, data]` as an event). */
export const sse = (events: [string, unknown][]): Response =>
  new Response(`retry: 3000\n\n${events.map(([name, data]) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`).join("")}`, {
    status: 200,
    headers: { "Content-Type": "text/event-stream; charset=utf-8" },
  });

export type Routes = Record<string, (url: URL, init: RequestInit) => Response>;

/** Returns the paths asked for, in order; `.urls` has the whole requests. */
export function fakeApi(routes: Routes): string[] & { urls: URL[] } {
  const urls: URL[] = [];
  const asked: string[] & { urls: URL[] } = Object.assign([] as string[], { urls });
  const base: Routes = {
    "/api/session": () =>
      json(200, { authenticated: true, expires_at: "2026-11-10T20:00:00Z", login_at: "2026-11-10T12:00:00Z", fresh_until: "2026-11-10T12:10:00Z" }),
    "/api/live": () => json(200, IDLE),
    "/api/meta": () => json(200, META),
    "/api/health": () => json(200, HEALTH),
    "/api/ops/backup.status": () => json(200, { id: "b".repeat(16), ok: true, result: BACKUP }),
    "/api/overview": () => json(200, overview()),
    "/api/runs": () => json(200, { runs: [], next: null }),
    "/api/logout": () => json(200, { ok: true }),
  };
  const table = { ...base, ...routes };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string | URL | Request, init: RequestInit = {}) => {
      const target = new URL(String(url), window.location.href);
      urls.push(target);
      asked.push(target.pathname);
      const route = table[target.pathname];
      return route === undefined ? json(404, { error: "not found" }) : route(target, init);
    }),
  );
  return asked;
}
