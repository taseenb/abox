// agent-harness@1's catalog answer: a harness lists its providers and models in the neutral shape
// (types.ts), and answerCatalog filters, searches and pages them for a request. Node's own modules only.
import type { Catalog, CatalogModel, CatalogProvider, CatalogRequest } from "./types.ts";

export type { Catalog, CatalogModel, CatalogProvider, CatalogRequest };

/** A request's limit: a whole number from 0 (0 or none: every model). */
function limitOf(value: unknown): number {
  if (value === undefined || value === null || value === "") return 0;
  const n = Number(value);
  if (!Number.isInteger(n) || n < 0) throw new Error(`catalog: limit ${String(value)} is not a whole number`);
  return n;
}

function cursorOf(value: unknown): number {
  if (value === undefined || value === null || value === "") return 0;
  const n = Number(value);
  if (!Number.isInteger(n) || n < 0) throw new Error(`catalog: cursor ${String(value)} is not one this catalog gave`);
  return n;
}

/**
 * The answer to request over a harness's full lists: the providers (only `provider`'s when given) with `key.sealed` set
 * for the ids in `sealed`, the models of those providers whose `provider/id`, name or an alias holds `query` (any case), a page
 * of `limit` from `cursor`, and `next`, the cursor of the following page (null at the end). The sealed providers'
 * models come first, each group in the harness's own order.
 */
export function answerCatalog(providers: CatalogProvider[], models: CatalogModel[], request: CatalogRequest = {}): Catalog {
  const limit = limitOf(request.limit);
  const from = cursorOf(request.cursor);
  const sealed = new Set(Array.isArray(request.sealed) ? request.sealed : []);
  const provider = typeof request.provider === "string" ? request.provider : "";
  const query = typeof request.query === "string" ? request.query.toLowerCase() : "";
  const ps = providers.filter((p) => provider === "" || p.id === provider)
    .map((p) => ({ ...p, key: { ...p.key, sealed: sealed.has(p.id) } }));
  const matched = models.filter((m) => (provider === "" || m.provider === provider) &&
    (query === "" || [`${m.provider}/${m.id}`, m.name, ...(m.aliases ?? [])].some((s) => s.toLowerCase().includes(query))))
    .sort((a, b) => Number(sealed.has(b.provider)) - Number(sealed.has(a.provider)));
  const end = limit === 0 ? matched.length : Math.min(matched.length, from + limit);
  return { providers: ps, models: matched.slice(from, end), next: end < matched.length ? String(end) : null };
}
