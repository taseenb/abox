import type { CatalogModel, CatalogProvider, OpModelCatalog } from "@api/types";

/** The words are the CLI's (`abox model list`). The harness searches (catalog.models' `query`); the page filters its answer. */

export const priceText = (cost: CatalogModel["cost"]): string => (cost === null ? "no price" : `$${cost.input} in / $${cost.output} out per 1M tokens`);

/** A table's price cell, dollars per million tokens in and out: `0.15/0.6`. */
export const priceShort = (cost: CatalogModel["cost"]): string => (cost === null ? "no price" : `${cost.input}/${cost.output}`);

/** A table's context cell: `1M`, `131K`; empty when the catalog does not say. */
export function contextText(tokens: number | null | undefined): string {
  if (tokens === null || tokens === undefined || !Number.isInteger(tokens) || tokens <= 0) return "";
  if (tokens >= 1_000_000) return `${Math.round(tokens / 100_000) / 10}M`;
  if (tokens >= 1000) return `${Math.floor(tokens / 1000)}K`;
  return String(tokens);
}

export interface CatalogFilter {
  query: string;
  keyed: boolean;
  tools: boolean;
  /** null: any price, unpriced models included. */
  maxInput: number | null;
}

export const NO_FILTER: CatalogFilter = { query: "", keyed: false, tools: false, maxInput: null };

export const providersById = (catalog: OpModelCatalog): Map<string, CatalogProvider> => new Map(catalog.providers.map((p) => [p.id, p]));

/** A sealed key or the harness's own sign-in: the provider can run, so the page asks for no key. */
export const keyed = (provider: CatalogProvider | undefined): boolean => provider?.key_sealed === true || provider?.sign_in === true;

export function filterPage(catalog: OpModelCatalog, filter: Omit<CatalogFilter, "query">): CatalogModel[] {
  const providers = providersById(catalog);
  const passed = catalog.models.filter((model) => {
    const provider = providers.get(model.provider);
    if (filter.keyed && !keyed(provider)) return false;
    if (filter.tools && model.tools !== true) return false;
    if (filter.maxInput !== null && (model.cost === null || model.cost.input > filter.maxInput)) return false;
    return true;
  });
  const sealed = (model: CatalogModel) => (keyed(providers.get(model.provider)) ? 0 : 1);
  return passed.sort((a, b) => sealed(a) - sealed(b) || (a.ref < b.ref ? -1 : a.ref > b.ref ? 1 : 0));
}

export const namesModel = (model: CatalogModel, current: string | undefined): boolean => {
  const base = current?.split("#")[0];
  return base !== undefined && (model.ref === base || (model.also ?? []).includes(base));
};

export const withVariant = (ref: string, variant: string): string => (variant === "" ? ref : `${ref}#${variant}`);

/** A reference's model and variant: `deepseek/deepseek-flash#max` is the model `deepseek/deepseek-flash`, variant `max`. */
export function splitRef(ref: string): { model: string; variant: string } {
  const at = ref.indexOf("#");
  return at < 0 ? { model: ref, variant: "" } : { model: ref.slice(0, at), variant: ref.slice(at + 1) };
}
