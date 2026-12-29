import type { OpCandidates, OpConfigApplied, OpConfigRead, OpExtensions, OpExtStatus, OpInspected, OpPeopleList, OpPlan, OpProjects, OpRepos, OpValues } from "@api/types";

import { done } from "./test-ops";

export const DIGEST = "d".repeat(64);
export const DIGEST2 = "e".repeat(64);

export function plan(over: Partial<OpPlan> = {}): OpPlan {
  return {
    source: "/home/charlie/.abox/config.json",
    base_digest: "b".repeat(64),
    digest: DIGEST,
    valid: true,
    problems: [],
    deployed: "/etc/abox/config.json",
    state: "changed",
    diff: ["--- /etc/abox/config.json", "+++ /home/charlie/.abox/config.json", "@@ -1,3 +1,3 @@", '-  "max_fix_loops": 2,', '+  "max_fix_loops": 3,'],
    repos: { added: [], removed: [] },
    projects: { added: [], removed: [], changed: [] },
    harness: { id: "opencode", state: "unchanged", dir: "/etc/abox/opencode", lines: [], diff: [], more: 0, problems: [] },
    units: [
      { unit: "abox-opencode.service", action: "none", why: [] },
      { unit: "abox-agentd.service", action: "reload", why: ["limits.max_fix_loops"] },
      { unit: "abox-web.service", action: "none", why: [] },
    ],
    extensions: [],
    ...over,
  };
}

export const planned = (over: Partial<OpPlan> = {}, digest = DIGEST) => ({ plan: plan({ ...over, digest }), digest });

export const applied = (over: Partial<OpConfigApplied> = {}): OpConfigApplied => ({
  plan: plan(),
  applied: true,
  restarted: ["abox-agentd.service"],
  backup: "/home/charlie/.abox/backups/config.json.20261117T120000.000Z",
  ...over,
});

export const CONFIG_TEXT = `{
  "schema_version": 4,
  "admin_user": "charlie",
  "repos": [],
  "limits": {
    "max_fix_loops": 2,
    "max_parallel_runs": "auto"
  },
  "extensions": {
    "opencode": {
      "models": {
        "default": "deepseek/deepseek-flash"
      }
    }
  }
}
`;

export const CONFIG: OpConfigRead = {
  doc: JSON.parse(CONFIG_TEXT) as unknown,
  text: CONFIG_TEXT,
  digest: "c".repeat(64),
  file: "/home/charlie/.abox/config.json",
  mtime: "2026-11-17T10:00:00Z",
  limit_defaults: [
    { key: "max_fix_loops", default: 2 },
    { key: "max_cost_per_run_usd", default: 2 },
    { key: "max_cost_per_day_usd", default: 15 },
    { key: "trail_retention_days", default: 30 },
    { key: "trail_max_mb", default: 1024 },
    { key: "max_parallel_runs", default: "auto" },
    { key: "max_builders_per_run", default: 1 },
    { key: "stall_min", default: 10 },
    { key: "stall_nudge", default: true },
    { key: "max_run_min", default: 0 },
    { key: "max_sessions", default: 50 },
  ],
};

export const REPOS: OpRepos = {
  file: "/home/charlie/.abox/config.json",
  repos: [
    {
      slug: "acme/api",
      entry: { slug: "acme/api", base: "main", setup: ["npm ci"], test: ["npm test"], enabled: true },
      values: 2,
      deployed: true,
      visibility: "private",
      project: "shop",
    },
    { slug: "acme/web", entry: { slug: "acme/web", base: "trunk", enabled: false }, values: 0, deployed: false },
  ],
};

export const VALUES: OpValues = {
  values: [
    { repo: "acme/api", name: "STRIPE_KEY", class: "secret", hosts: ["api.stripe.com"], created_at: "2026-11-16T10:00:00Z", updated_at: "2026-11-17T09:00:00Z" },
    { repo: "acme/api", name: "NODE_ENV", class: "plain", created_at: "2026-11-16T10:00:00Z", updated_at: "2026-11-16T10:00:00Z" },
  ],
};

export const CANDIDATES: OpCandidates = {
  repos: [
    { slug: "acme/api", default_branch: "main", private: true, managed: true },
    { slug: "acme/docs", default_branch: "main", private: false, managed: false },
    { slug: "acme/mobile", default_branch: "develop", private: true, managed: false },
  ],
  truncated: false,
};

export const INSPECTED: OpInspected = {
  slug: "acme/mobile",
  default_branch: "develop",
  visibility: "private",
  proposal: { stacks: ["node"], setup: ["pnpm install --frozen-lockfile"], test: ["pnpm test"], needs: ["pnpm"], pins: false },
};

export const EXTENSIONS: OpExtensions = {
  file: "/home/charlie/.abox/config.json",
  extensions: [
    { id: "docker", name: "Docker", description: "Docker for the agents' runs.", version: "1.0.0", installed: "1.0.0", status: "installed", configured: true, origin: "abox", options: {}, config: {} },
    {
      id: "hindsight",
      name: "Memory",
      description: "Hindsight memory for the agents.",
      version: "1.2.0",
      configured: false,
      origin: "abox",
      options: {
        llm: {
          type: "object",
          description: "Memory's own model.",
          required: ["provider", "model"],
          properties: {
            provider: { type: "string", format: "provider-id", description: "The provider's id." },
            model: { type: "string", format: "non-empty", description: "The model's id at that provider." },
            reasoning: { type: "string", enum: ["none", "low", "medium", "high"], description: "How much the model reasons." },
          },
        },
        ports: {
          type: "object",
          description: "Memory's port.",
          properties: { ui: { type: "number", format: "port", default: 9999, description: "The web UI's port." } },
        },
      },
    },
    { id: "mise", name: "mise", description: "Runtimes a repository pins.", version: "1.0.0", configured: false, origin: "abox", options: {} },
  ],
};

export const EXT_STATUS: OpExtStatus = {
  extensions: [{ id: "docker", installed: true, version: "1.0.0", status: "installed", units: [{ name: "docker.service", state: "active" }], health: { check: "docker info", ok: true }, ok: true }],
  ok: true,
};

export const PROJECTS: OpProjects = {
  file: "/home/charlie/.abox/config.json",
  projects: [{ name: "shop", repos: ["acme/api"], max_parallel_runs: 2, effective_timeout_min: 45, deployed: true }],
};

/** The box's list (alice, two ids) and the project shop's own list, not applied yet. */
export const PEOPLE: OpPeopleList = {
  file: "/home/charlie/.abox/config.json",
  lists: [
    { people: [{ name: "alice", ids: ["github:alice#583231", "slack:U1"] }], deployed: true },
    { project: "shop", people: [{ name: "bob", ids: ["github:bob"] }], deployed: false },
  ],
};

/** Every read of the configuration's pages: `opsBox` leaves them out of its writes. */
export const READS = [
  "config.read",
  "config.deployed",
  "config.validate",
  "config.backups",
  "repos.list",
  "projects.list",
  "repos.candidates",
  "repos.inspect",
  "secret.list",
  "ext.list",
  "ext.status",
  "harness.files_list",
  "harness.files_read",
  "prompts.list",
  "prompts.read",
  "prompts.backups",
];

/** An operation with a plan and an apply. */
export const planOp =
  (answer = applied()) =>
  (body: Record<string, unknown>) =>
    body["step"] === "plan" ? done(planned()) : done(answer);

export const NOTICE = "Restarted: abox-agentd.service.";
