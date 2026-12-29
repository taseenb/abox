import { randomBytes } from "node:crypto";

import type { OpHarnessShow, OpHarnessState, OpHarnessStatus } from "../src/observe/ops-types-harness.js";
import type { OpPlan } from "../src/observe/ops-types.js";
import type { OpAuthStatus, OpModelCatalog, OpModels, OpProviders } from "../src/observe/types.js";

/**
 * Development only: the Settings operations of the fixture's admin helper. Writes change this state, never a file; no
 * key is kept (only its length). With `github` (the fixture's stand-in for github.com, `fake-github.ts`), the App's
 * hand-off begins and its form posts there; without, the begin is refused.
 */

const PROBE_AT = "2026-11-17T10:00:00Z";
const NAMES = ["Flash", "Pro", "Mini", "Large", "Coder", "Reasoner", "Vision", "Instant", "Turbo", "Lite"];

function catalog(): OpModelCatalog {
  const providers: OpModelCatalog["providers"] = [
    { id: "deepseek", name: "DeepSeek", env_names: ["DEEPSEEK_API_KEY"], one_key: true, openai_style: true, key_sealed: true, testable: true, used_by: ["default model", "small model"] },
    { id: "groq", name: "Groq", env_names: ["GROQ_API_KEY"], one_key: true, openai_style: true, key_sealed: false, testable: true, used_by: [] },
    { id: "openrouter", name: "OpenRouter", env_names: ["OPENROUTER_API_KEY"], one_key: true, openai_style: true, key_sealed: false, testable: true, used_by: [] },
    { id: "anthropic", name: "Anthropic", env_names: ["ANTHROPIC_API_KEY"], one_key: true, openai_style: false, key_sealed: true, testable: false, used_by: ["role reviewer"] },
    { id: "amazon-bedrock", name: "Amazon Bedrock", env_names: ["AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_REGION"], one_key: false, openai_style: false, key_sealed: false, testable: false, used_by: [] },
  ];
  const models: OpModelCatalog["models"] = [
    { ref: "deepseek/deepseek-flash", provider: "deepseek", name: "DeepSeek Flash", cost: { input: 0.15, output: 0.6 }, context: 1_000_000, output: 65_536, tools: true, variants: ["none", "low", "high", "max"] },
    { ref: "deepseek/deepseek-v4-pro", provider: "deepseek", name: "DeepSeek V4 Pro", cost: { input: 3, output: 12 }, context: 1_000_000, output: 65_536, tools: true, variants: [] },
    { ref: "groq/openai/gpt-oss-20b", provider: "groq", name: "GPT OSS 20B", cost: { input: 0.075, output: 0.3 }, context: 131_072, output: 65_536, tools: true, variants: ["low", "medium", "high"] },
    { ref: "groq/allam-2-7b", provider: "groq", name: "ALLaM 2 7B", cost: null, context: 4096, output: 4096, tools: false, variants: [] },
    { ref: "anthropic/claude-haiku-5-5", provider: "anthropic", name: "Claude Haiku 5.5", cost: { input: 1, output: 5 }, context: 200_000, output: 64_000, tools: true, variants: [] },
    { ref: "amazon-bedrock/claude-x", provider: "amazon-bedrock", name: "Claude X", cost: { input: 2, output: 8 }, context: 200_000, output: 8192, tools: null, variants: [] },
  ];
  for (let n = 0; n < 300; n += 1) {
    const name = `${NAMES[n % NAMES.length]} ${Math.floor(n / NAMES.length) + 1}`;
    const slug = name.toLowerCase().replace(/ /g, "-");
    models.push({ ref: `openrouter/vendor-${n % 7}/${slug}`, provider: "openrouter", name, cost: n % 9 === 0 ? null : { input: (n % 13) * 0.25, output: (n % 13) * 1.5 }, context: 32_768 * ((n % 6) + 1), output: 8192, tools: n % 5 !== 0, variants: [] });
  }
  return { v: 1, source: "bundled", built_at: PROBE_AT, providers, models };
}

export interface FakeSettings {
  answer(op: string, args: Record<string, unknown>): { ok: true; result: unknown } | { ok: false; kind: string; detail: string } | undefined;
  /** The state of the hand-off begun last, or null. */
  handoffState(): string | null;
}

export function fakeSettings(options: { github?: string } = {}): FakeSettings {
  const cat = catalog();
  const sealed = new Set(["github_token", "github_app_key", "opencode_server_password", "provider_deepseek", "provider_anthropic"]);
  const roles: Record<string, string> = { reviewer: "anthropic/claude-haiku-5-5" };
  let fallback = "deepseek/deepseek-flash#high";
  let small: string | undefined = "deepseek/deepseek-flash";
  const mode = "token";
  let state: string | null = null;
  // the box's harnesses: both installed, OpenCode the default; Settings > Models and Health > Harnesses
  let harness = "opencode";

  const keyed = (provider: string) => sealed.has(`provider_${provider}`);
  const refresh = () => {
    for (const provider of cat.providers) provider.key_sealed = keyed(provider.id);
  };
  const modelOf = (kind: string, ref: string): OpModels["models"][number] => {
    const [base = ref] = ref.split("#");
    const provider = base.split("/")[0] ?? "";
    const found = cat.models.find((model) => model.ref === base);
    const price = found === undefined ? "not found" : found.cost === null ? "no price" : `$${found.cost.input} in / $${found.cost.output} out per 1M tokens`;
    const prices = found?.cost ? { input: found.cost.input, output: found.cost.output } : {};
    return { kind, ref, key_sealed: keyed(provider), found: found !== undefined, price, ...prices, ...(found?.variants.length ? { variants: found.variants } : {}), ...(found?.context ? { context: found.context } : {}) };
  };
  const users = (provider: string): string[] => {
    const list: string[] = [];
    if (fallback.startsWith(`${provider}/`)) list.push("default model");
    if (small?.startsWith(`${provider}/`)) list.push("small model", "Memory");
    for (const [role, ref] of Object.entries(roles)) if (ref.startsWith(`${provider}/`)) list.push(`role ${role}`);
    return list;
  };
  const probe = { at: PROBE_AT, ok: true, verdict: "ok" };
  const harnessShow = (): OpHarnessShow => ({
    default: harness,
    harnesses: [
      { id: "claude-code", name: "Claude", installed: true, default: harness === "claude-code", model: "anthropic/claude-sonnet-5-5" },
      { id: "opencode", name: "OpenCode", installed: true, default: harness === "opencode", model: fallback },
    ],
  });
  // abox harness status's facts (cli/testdata/golden/ops/harness-status.json's shape), the default first; with `checks`
  // the doctor's rows about each harness that are not ok
  const harnessStatus = (checks: boolean): OpHarnessStatus => {
    const [ref = fallback, variant] = fallback.split("#");
    const opencode: OpHarnessState = {
      id: "opencode",
      name: "OpenCode",
      default: harness === "opencode",
      version: "1.4.2",
      pins: [{ name: "opencode-linux-arm64", version: "1.0.150", installed: "1.0.150", pinned: true }],
      models: [
        { role: "default", ref, ...(variant ? { variant } : {}), key: keyed(ref.split("/")[0] ?? "") ? "sealed" : "missing" },
        { role: "lead", uses_default: true },
        ...Object.entries(roles).map(([role, r]) => ({ role, ref: r, key: keyed(r.split("/")[0] ?? "") ? "sealed" : "missing" })),
      ],
      credential: { mode: "keys", providers: [...new Set([ref, ...Object.values(roles)].map((r) => r.split("/")[0] ?? ""))].sort() },
      missing_keys: [],
      service: { unit: "abox-opencode.service", state: "idle" },
      server: { unit: "abox-dev-opencode.service", state: "inactive" },
      sessions: 0,
      runs: { running: 1, ended_today: 3, spend_today_usd: 0.42 },
      plugins: ["hindsight"],
      mcp_servers: ["hindsight"],
      unwired: [],
    };
    const claude: OpHarnessState = {
      id: "claude-code",
      name: "Claude",
      default: harness === "claude-code",
      version: "1.2.0",
      pins: [{ name: "@anthropic-ai/claude-code", version: "2.1.3", installed: "2.1.1", pinned: false }],
      models: [
        { role: "default", ref: "anthropic/claude-sonnet-5-5", key: "sign-in" },
        { role: "triage", ref: "openai/gpt-6-mini", key: "missing" },
      ],
      credential: { mode: "sign-in" },
      signin: { state: "until", ends_at: "2027-01-01T08:00:00Z" },
      missing_keys: ["openai"],
      service: { unit: "abox-claude-code.service", state: "active" },
      server: { unit: "abox-dev-claude-code.service", state: "active" },
      sessions: 1,
      runs: { running: 0, ended_today: 2, spend_today_usd: 1.5 },
      plugins: [],
      mcp_servers: ["hindsight"],
      unwired: ["memory"],
    };
    if (checks) {
      opencode.checks = [];
      claude.checks = [
        { status: "warn", name: "Claude pins", detail: "@anthropic-ai/claude-code 2.1.1 is installed where its manifest pins 2.1.3. Run sudo abox upgrade", harness: "claude-code" },
        { status: "warn", name: "Claude keys", detail: "role triage uses openai/gpt-6-mini, and no key is sealed for openai. Run sudo abox provider login openai", harness: "claude-code" },
      ];
    }
    const all = harness === "opencode" ? [opencode, claude] : [claude, opencode];
    return { default: harness, harnesses: all, ...(checks ? { checked: true } : {}) };
  };
  // typed as the box's plan, so a field the plan gains is one the fixture must carry (a Review draws it whole)
  const planOf = (): OpPlan => ({
    source: "/home/admin/.abox/config.json",
    base_digest: "e".repeat(64),
    valid: true,
    problems: [],
    state: "changed" as const,
    diff: ["~ extensions.opencode.models"],
    repos: { added: [], removed: [] },
    projects: { added: [], removed: [], changed: [] },
    harness: { id: "", state: "" as const, dir: "", lines: [], diff: [], more: 0, problems: [] },
    units: [],
    extensions: [],
  });

  return {
    handoffState: () => state,
    answer(op, args) {
      switch (op) {
        case "auth.status": {
          const view: OpAuthStatus = {
            credentials: [
              { name: "opencode_server_password", label: "OpenCode server password (opencode_server_password)", sealed: true, size: 412 },
              { name: "github_token", label: "Extension github's github_token", sealed: sealed.has("github_token"), owner: "github", ...(sealed.has("github_token") ? { size: 412 } : {}) },
              { name: "github_app_key", label: "Extension github's github_app_key", sealed: sealed.has("github_app_key"), owner: "github", ...(sealed.has("github_app_key") ? { size: 2264 } : {}) },
              { name: "hindsight_db_password", label: "Extension hindsight's hindsight_db_password", sealed: false, owner: "hindsight" },
            ],
            key_mode: "host",
          };
          return { ok: true, result: view };
        }
        case "provider.list": {
          const ids = [...new Set([...cat.providers.filter((p) => keyed(p.id) || users(p.id).length > 0).map((p) => p.id)])];
          const view: OpProviders = {
            providers: ids.map((id) => {
              const provider = cat.providers.find((p) => p.id === id);
              return { id, credential: `provider_${id}`, sealed: keyed(id), users: users(id), env_names: provider?.env_names ?? [], testable: provider?.testable ?? false, ...(keyed(id) && provider?.testable ? { probe } : {}) };
            }),
          };
          return { ok: true, result: view };
        }
        case "model.show": {
          const models = [modelOf("default", fallback), ...(small !== undefined ? [modelOf("small", small)] : []), ...Object.entries(roles).map(([role, ref]) => modelOf(`role ${role}`, ref))];
          const view: OpModels = { models, has_default: true, has_small: small !== undefined, harness: "OpenCode" };
          return { ok: true, result: view };
        }
        case "catalog.models": {
          refresh();
          // the harness's matching: the reference, the name or an alias holds the query
          const query = String((args as { query?: unknown } | undefined)?.query ?? "").toLowerCase();
          const models = cat.models.filter((m) => [m.ref, m.name, ...(m.aliases ?? [])].some((t) => t.toLowerCase().includes(query)));
          return { ok: true, result: { ...cat, models } };
        }
        case "harness.show":
          return { ok: true, result: harnessShow() };
        case "harness.status":
          return { ok: true, result: harnessStatus(args.checks === true) };
        case "harness.default": {
          const id = String(args.id ?? "");
          if (!harnessShow().harnesses.some((h) => h.id === id)) return { ok: false, kind: "refused", detail: `no harness ${id} on the box` };
          // the harness the box already has: the plan says so, and the Review offers no Apply
          if (args.step === "plan") {
            const plan = id === harness ? { ...planOf(), state: "identical" as const, diff: [] } : planOf();
            return { ok: true, result: { plan, digest: "f".repeat(64), ...(id === harness ? { unchanged: true } : {}) } };
          }
          harness = id;
          return { ok: true, result: { applied: true, restarted: [] } };
        }
        case "ext.add": {
          // an answer's extension: its plan names it; the fixture adds nothing
          if (args.step === "plan") return { ok: true, result: { plan: { ...planOf(), diff: [`+ extensions.${String(args.id ?? "")}`] }, digest: "f".repeat(64) } };
          return { ok: true, result: { applied: true, restarted: [] } };
        }
        case "skills.write": {
          // an answer's skill: its plan shows each put file's whole text; the apply names what it saved
          const put = Array.isArray(args.put) ? (args.put as Array<{ name?: unknown; files?: Record<string, unknown> }>) : [];
          if (put.length === 0) return { ok: false, kind: "bad-request", detail: "put or remove at least one skill" };
          if (args.step === "plan") {
            const skills = put.map((p) => ({
              name: String(p.name ?? ""),
              action: "add",
              files: Object.entries(p.files ?? {}).map(([path, b64]) => {
                const text = Buffer.from(String(b64), "base64").toString("utf8");
                return { path, text, bytes: Buffer.byteLength(text) };
              }),
            }));
            return { ok: true, result: { digest: "f".repeat(64), skills } };
          }
          return { ok: true, result: { put: put.map((p) => String(p.name ?? "")), removed: [] } };
        }
        case "auth.test":
          return { ok: true, result: { ok: true, results: { github: { ok: true, result: { mode, login: "octo-admin" } } } } };
        case "provider.test":
          return { ok: true, result: { ok: true, probes: {} } };
        case "provider.login": {
          const id = String(args.id ?? "");
          if (!cat.providers.some((p) => p.id === id)) return { ok: false, kind: "refused", detail: `unknown provider '${id}': it is not in the OpenCode catalog` };
          sealed.add(`provider_${id}`);
          return { ok: true, result: { sealed: true, probe, applied: true, restarted: [] } };
        }
        case "provider.logout": {
          const id = String(args.id ?? "");
          if (users(id).length > 0) return { ok: false, kind: "refused", detail: `provider ${id} is used by ${users(id).join(", ")}` };
          sealed.delete(`provider_${id}`);
          return { ok: true, result: { removed: true } };
        }
        case "model.set": {
          const ref = String(args.ref ?? "");
          const role = String(args.role ?? "");
          // the plan step writes nothing: the plan the apply step then takes by its digest
          if (args.step === "plan") return { ok: true, result: { plan: planOf(), digest: "f".repeat(64) } };
          if (args.target === "default") fallback = ref;
          else if (args.target === "small") small = args.clear === true ? undefined : ref;
          else if (args.clear === true) delete roles[role];
          else roles[role] = ref;
          const shown = args.clear === true ? undefined : modelOf("x", ref);
          return { ok: true, result: { target: args.target, ...(role !== "" ? { role } : {}), ref: shown?.ref ?? "", found: shown?.found ?? null, price: shown?.price ?? "", key_sealed: shown?.key_sealed ?? true, applied: true } };
        }
        case "github.app_begin": {
          // never github.com, where a click makes a real App: the fixture's stand-in, or a refusal
          if (options.github === undefined) return { ok: false, kind: "refused", detail: "the fixture box creates no GitHub App without its stand-in for github.com" };
          state = randomBytes(32).toString("hex");
          const name = typeof args.name === "string" && args.name !== "" ? args.name : "abox-fixture";
          const manifest = JSON.stringify({ name, url: "http://127.0.0.1", redirect_url: `${String(args.return_origin)}/api/handoff/callback`, public: false });
          const expires = new Date(Date.now() + 15 * 60_000).toISOString();
          return { ok: true, result: { post_url: `${options.github}/settings/apps/new?state=${state}`, manifest, state, expires_at: expires, name, account: "acme", org: true } };
        }
        case "github.app_convert":
          sealed.add("github_app_key");
          return {
            ok: true,
            result: { app_id: 123456, slug: "abox-fixture", login: "abox-fixture[bot]", install_url: "https://github.com/apps/abox-fixture/installations/new", sealed: true, probe, repos: true },
          };
        case "github.app_status":
          return {
            ok: true,
            result: {
              auth: mode,
              key_sealed: sealed.has("github_app_key"),
              ok: true,
              app_id: 123456,
              app: "abox-fixture",
              login: "abox-fixture[bot]",
              repos: [
                { slug: "acme/api", state: "installed" },
                { slug: "acme/web", state: "not-installed", link: "https://github.com/apps/abox-fixture/installations/new" },
              ],
              usable: true,
            },
          };
        default:
          return undefined;
      }
    },
  };
}
