// OpenCode's catalog in agent-harness@1's neutral shape (providers, their key variables and API, models with price,
// limits, tools, variants); the core never sees OpenCode's own JSON.
import type { CatalogModel, CatalogProvider, ModelProblem } from "../contracts/agent-harness@1/types.ts";

type Obj = Record<string, unknown>;
const obj = (v: unknown): Obj => (v && typeof v === "object" && !Array.isArray(v) ? (v as Obj) : {});
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
/** A value as text: a string as it is, anything else as compact JSON (a setting OpenCode gives as an object). */
const text = (v: unknown): string => (typeof v === "string" ? v : v === undefined || v === null || v === false ? "" : JSON.stringify(v));

/**
 * The packages known to answer `GET <base>/models` with a Bearer token (the core's key probe) and that an extension
 * takes as OpenAI-compatible (`api: "openai"`); a name ending in `/` covers the folder. Anything else is not probed: a
 * false failure would stop an admin from storing a good key.
 */
const OPENAI_STYLE = [
  "@opencode/ai/providers/openai-compatible", "@opencode/ai/providers/openai-compatible/", "@opencode/ai/providers/openai/",
  "@opencode/ai/providers/deepseek", "@opencode/ai/providers/groq", "@opencode/ai/providers/mistral",
  "@opencode/ai/providers/openrouter", "@opencode/ai/providers/xai", "@opencode/ai/providers/togetherai",
  "@opencode/ai/providers/fireworks", "@opencode/ai/providers/deepinfra", "@opencode/ai/providers/cerebras",
  "@opencode/ai/providers/moonshot/", "@opencode/ai/providers/zai/",
];

/** The API a package speaks, "" when none an extension may use. */
export function apiOf(pkg: string): string {
  if (OPENAI_STYLE.some((p) => pkg === p || (p.endsWith("/") && pkg.startsWith(p)))) return "openai";
  if (pkg === "@opencode/ai/providers/anthropic") return "anthropic";
  if (pkg === "@opencode/ai/providers/google") return "gemini";
  return "";
}

const methods = (entry: unknown, type: string): Obj[] => arr(obj(entry).methods).map(obj).filter((m) => m.type === type);

/** An integration's key variables, in order. */
export function envNames(entry: unknown): string[] {
  return methods(entry, "env").flatMap((m) => arr(m.names).map(str).filter((n) => n !== ""));
}

/** Every key variable of the integrations, each once: the server gets each as a placeholder, so it lists every model. */
export function allEnvNames(integrations: unknown): string[] {
  return [...new Set(arr(obj(integrations).data).flatMap(envNames))];
}

/**
 * The integration list as a server with no key set lists it: a server whose environment answers a key form's questions
 * (OpenCode 2.4: Cloudflare's account and gateway) lists that key method without its form, which `condense` reads as the
 * provider's `extra`; `forms` holds each form's questions by integration id (src/generated-keys.ts).
 */
export function withForms(integrations: unknown, forms: Readonly<Record<string, readonly string[]>>): unknown {
  const data = arr(obj(integrations).data).map((raw) => {
    const entry = obj(raw);
    const titles = forms[str(entry.id)];
    if (titles === undefined) return raw;
    const methods = arr(entry.methods).map((m) => (obj(m).type === "key" && arr(obj(m).form).length === 0 ? { ...obj(m), form: titles.map((title) => ({ title })) } : m));
    return { ...entry, methods };
  });
  return { ...obj(integrations), data };
}

/** The neutral lists from OpenCode's three answers (none `custom`: that is config.json's); a provider with models but no integration takes its id as its name. */
export function condense(integrations: unknown, providers: unknown, models: unknown):
  { providers: CatalogProvider[]; models: CatalogModel[] } {
  const endpoints = new Map<string, { url: string; pkg: string }>();
  for (const p of arr(obj(providers).data)) {
    const url = text(obj(obj(p).settings).baseURL);
    if (url !== "") endpoints.set(str(obj(p).id), { url, pkg: text(obj(p).package) });
  }
  const out: CatalogProvider[] = [];
  const known = new Set<string>();
  const add = (id: string, name: string, env: string[], extra: string): void => {
    known.add(id);
    const ep = endpoints.get(id);
    const provider: CatalogProvider = { id, name: name || id, key: { env, sealed: false }, custom: false };
    if (extra !== "") provider.key.extra = extra;
    const api = ep ? apiOf(ep.pkg) : "";
    if (api !== "") provider.api = api;
    if (ep) provider.base_url = ep.url;
    out.push(provider);
  };
  for (const e of arr(obj(integrations).data)) {
    const id = str(obj(e).id);
    if (id === "" || known.has(id)) continue;
    const extra = methods(e, "key").flatMap((m) => arr(m.form).map((f) => str(obj(f).title))).join("; ");
    add(id, str(obj(e).name), envNames(e), extra);
  }
  const list: CatalogModel[] = [];
  for (const raw of arr(obj(models).data)) {
    const m = obj(raw);
    const provider = str(m.providerID);
    const id = str(m.id) || str(m.modelID);
    if (provider === "" || id === "") continue;
    const model: CatalogModel = { provider, id, name: str(m.name) || id };
    if (Array.isArray(m.variants)) model.variants = m.variants.map((v) => str(obj(v).id)).filter((v) => v !== "");
    const cost = obj(arr(m.cost)[0]);
    const input = num(cost.input);
    const output = num(cost.output);
    if (input !== undefined && output !== undefined) model.price = { input, output };
    const context = num(obj(m.limit).context);
    if (context !== undefined) model.context = context;
    const most = num(obj(m.limit).output);
    if (most !== undefined) model.output = most;
    const tools = obj(m.capabilities).tools;
    if (typeof tools === "boolean") model.tools = tools;
    list.push(model);
    if (!known.has(provider)) add(provider, provider, [], "");
  }
  return { providers: out, models: list };
}

/** The problems of `{role: ref}` against the lists: an unknown provider or model, or a variant the model lacks. */
export function checkRoles(roles: Record<string, string>, providers: CatalogProvider[], models: CatalogModel[]): ModelProblem[] {
  const problems: ModelProblem[] = [];
  for (const [role, ref] of Object.entries(roles ?? {})) {
    const value = String(ref ?? "");
    if (value === "") continue;
    const [base = "", variant] = value.split("#", 2);
    const at = base.indexOf("/");
    const provider = at > 0 ? base.slice(0, at) : "";
    const id = at > 0 ? base.slice(at + 1) : "";
    if (provider === "" || id === "") {
      problems.push({ role, ref: value, detail: "must be provider/model or provider/model#variant" });
      continue;
    }
    if (!providers.some((p) => p.id === provider)) {
      problems.push({ role, ref: value, detail: `provider ${provider} is not in OpenCode's catalog` });
      continue;
    }
    const model = models.find((m) => m.provider === provider && m.id === id);
    if (!model) {
      problems.push({ role, ref: value, detail: `model ${id} was not found for provider ${provider}` });
      continue;
    }
    if (variant !== undefined && model.variants !== undefined && !model.variants.includes(variant)) {
      const detail = model.variants.length === 0 ? `model ${base} has no variants` : `model ${base} has no variant ${variant} (its variants: ${model.variants.join(", ")})`;
      problems.push({ role, ref: value, detail, cause: "variant" });
    }
  }
  return problems;
}
