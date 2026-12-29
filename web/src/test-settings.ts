import type { OpAuthStatus, OpModelCatalog, OpModels, OpProviders } from "@api/types";


export const CATALOG: OpModelCatalog = {
  v: 1,
  source: "bundled",
  built_at: "2026-11-17T10:00:00Z",
  providers: [
    { id: "deepseek", name: "DeepSeek", env_names: ["DEEPSEEK_API_KEY"], one_key: true, openai_style: true, key_sealed: true, testable: true, used_by: ["default model"] },
    { id: "groq", name: "Groq", env_names: ["GROQ_API_KEY"], one_key: true, openai_style: true, key_sealed: false, testable: true, used_by: [] },
    { id: "bedrock", name: "Amazon Bedrock", env_names: ["AWS_ACCESS_KEY_ID"], one_key: false, openai_style: false, key_sealed: false, testable: false, used_by: [] },
  ],
  models: [
    { ref: "groq/allam-2-7b", provider: "groq", name: "ALLaM 2 7B", cost: null, context: 4096, output: 4096, tools: false, variants: ["low", "high"] },
    { ref: "groq/openai/gpt-oss-20b", provider: "groq", name: "GPT OSS 20B", cost: { input: 0.1, output: 0.5 }, context: 131072, output: 65536, tools: true, variants: [], aliases: ["oss-small"] },
    { ref: "deepseek/deepseek-v4-pro", provider: "deepseek", name: "DeepSeek V4 Pro", cost: { input: 3, output: 12 }, context: 1000000, output: 65536, tools: true, variants: [] },
    { ref: "deepseek/deepseek-flash", provider: "deepseek", name: "DeepSeek Flash", cost: { input: 0.15, output: 0.6 }, context: 1000000, output: 65536, tools: true, variants: ["none", "low", "high", "max"] },
    { ref: "bedrock/claude-x", provider: "bedrock", name: "Claude X", cost: { input: 2, output: 8 }, context: 200000, output: 8192, tools: null, variants: [] },
  ],
};

/** catalog.models as the harness answers it: the models whose reference, name or alias holds the query (any case). */
export function catalogAnswer(body: Record<string, unknown> = {}): OpModelCatalog {
  const query = String(body["query"] ?? "").toLowerCase();
  const models = CATALOG.models.filter((model) => [model.ref, model.name, ...(model.aliases ?? [])].some((text) => text.toLowerCase().includes(query)));
  return { ...CATALOG, models };
}

export const AUTH: OpAuthStatus = {
  credentials: [
    { name: "opencode_server_password", label: "OpenCode server password (opencode_server_password)", sealed: true, size: 412 },
    { name: "github_app_key", label: "Extension github's github_app_key", sealed: true, file: "abox-github-app-key.cred", owner: "github", size: 2264 },
    { name: "github_token", label: "Extension github's github_token", sealed: false, owner: "github", not_used: "auth app", seal: "sudo abox github token" },
    { name: "hindsight_db_password", label: "Extension hindsight's hindsight_db_password", sealed: false, owner: "hindsight" },
    { name: "provider_deepseek", label: "Provider deepseek key (provider_deepseek)", sealed: true, provider: "deepseek", probe: { at: "2026-11-17T09:00:00Z", ok: true, verdict: "ok" } },
  ],
  key_mode: "host",
};

export const PROVIDERS: OpProviders = {
  providers: [
    { id: "deepseek", credential: "provider_deepseek", sealed: true, users: ["default model", "Memory"], env_names: ["DEEPSEEK_API_KEY"], testable: true, probe: { at: "2026-11-17T09:00:00Z", ok: true, verdict: "ok" } },
    { id: "groq", credential: "provider_groq", sealed: true, users: [], env_names: ["GROQ_API_KEY"], testable: true },
    { id: "anthropic", credential: "provider_anthropic", sealed: false, users: ["role reviewer"], env_names: ["ANTHROPIC_API_KEY"], testable: false },
  ],
};

export const MODELS: OpModels = {
  models: [
    { kind: "default", ref: "deepseek/deepseek-flash#max", key_sealed: true, found: true, price: "$0.15 in / $0.6 out per 1M tokens", input: 0.15, output: 0.6, variants: ["none", "low", "high", "max"], context: 1000000 },
    { kind: "role reviewer", ref: "anthropic/claude-haiku-5-5", key_sealed: false, found: true, price: "$1 in / $5 out per 1M tokens", input: 1, output: 5, context: 200000 },
  ],
  has_default: true,
  has_small: false,
};
