// The claude-code catalog: Anthropic's models as the SDK lists them at the pin (generated-models.ts), each effort level a
// variant, with list prices kept here, and the model check of the option `models`. Node's own modules only.
import { answerCatalog } from "../contracts/agent-harness@1/catalog.ts";
import type { Catalog, CatalogModel, CatalogRequest, ModelProblem } from "../contracts/agent-harness@1/types.ts";
import { GENERATED } from "./generated-models.ts";

const PROVIDER = "anthropic";

/** Anthropic's list prices by model id (USD per million tokens); a model without one is unpriced. */
const PRICES: Readonly<Record<string, { name: string; input: number; output: number }>> = {
  "claude-opus-5-5": { name: "Claude Opus 5.5", input: 4, output: 20 },
  "claude-sonnet-5-5": { name: "Claude Sonnet 5.5", input: 2, output: 10 },
  "claude-haiku-5-5": { name: "Claude Haiku 5.5", input: 0.1, output: 0.5 },
  "claude-fable-5-2": { name: "Claude Fable 5.2", input: 8, output: 40 },
};

export const MODELS: ReadonlyArray<CatalogModel> = GENERATED.map((g) => {
  const p = PRICES[g.id];
  return {
    provider: PROVIDER, id: g.id, name: p?.name ?? g.id, variants: [...g.efforts], aliases: [...g.aliases],
    ...(p ? { price: { input: p.input, output: p.output } } : {}),
  };
});

export function catalog(request: CatalogRequest = {}): Catalog {
  return answerCatalog([{ id: PROVIDER, name: "Anthropic", key: { env: ["ANTHROPIC_API_KEY"], sealed: false }, custom: false, api: PROVIDER }],
    MODELS.map((m) => ({ ...m, variants: [...(m.variants ?? [])], aliases: [...(m.aliases ?? [])] })), request);
}

/** The SDK's model id and effort of a reference (`anthropic/claude-sonnet-5-5#high`), or why it is none. */
export function modelOf(ref: string): { model: string; effort?: string } | { detail: string; cause?: "variant" } {
  const value = String(ref ?? "").trim();
  const [path, variant] = value.split("#", 2);
  const at = (path ?? "").indexOf("/");
  const provider = at > 0 ? path!.slice(0, at) : "";
  const model = at > 0 ? path!.slice(at + 1) : "";
  if (provider === "" || model === "") return { detail: "must be anthropic/MODEL or anthropic/MODEL#EFFORT" };
  if (provider !== PROVIDER) return { detail: `Claude runs Anthropic's models only (anthropic/MODEL), not ${provider}'s` };
  const found = MODELS.find((m) => m.id === model);
  if (!found) return { detail: `${model} is not one of Claude's models (${MODELS.map((m) => m.id).join(", ")})` };
  if (variant === undefined) return { model };
  const efforts = found.variants ?? [];
  if (!efforts.includes(variant)) {
    return { detail: `${model} has no effort ${variant} (its efforts: ${efforts.join(", ")})`, cause: "variant" };
  }
  return { model, effort: variant };
}

/** The problems of `{role: ref}`; none when each can run. */
export function check(roles: Record<string, string>): ModelProblem[] {
  const problems: ModelProblem[] = [];
  for (const [role, ref] of Object.entries(roles ?? {})) {
    const got = modelOf(ref);
    if ("detail" in got) problems.push({ role, ref, detail: got.detail, ...(got.cause ? { cause: got.cause } : {}) });
  }
  return problems;
}
