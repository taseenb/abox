import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";

import type { OpAuthStatus, OpHarnessShow, OpModelCatalog, OpModels, OpProviders, PageView } from "@api/types";

import { api } from "./api";

/** Each read goes through an admin-helper operation, not a GET route: only root reads the credential store. */

/** `box.Roles` (cli/internal/box/config.go), in the order the box lists them. */
export const ROLES = ["triage", "lead", "builder", "reviewer", "explorer"] as const;
export type Role = (typeof ROLES)[number];

export const SETTINGS_KEY = ["settings"] as const;
export const CATALOG_KEY = ["catalog"] as const;

const READ = { staleTime: 30_000, refetchOnWindowFocus: false } as const;

export const useAuthStatus = () => useQuery({ queryKey: [...SETTINGS_KEY, "auth"], queryFn: () => api.op<OpAuthStatus>("auth.status"), ...READ });
export const useProviders = () => useQuery({ queryKey: [...SETTINGS_KEY, "providers"], queryFn: () => api.op<OpProviders>("provider.list"), ...READ });
/** model.show of a harness (none: the default's); another harness has its own models. */
export const useModels = (harness?: string) =>
  useQuery({ queryKey: [...SETTINGS_KEY, "models", harness ?? ""], queryFn: () => api.op<OpModels>("model.show", harness !== undefined ? { harness } : {}), ...READ });
/** harness.show; `enabled` false asks nothing (the Runs list asks only when its rows name more than one harness). */
export const useHarnesses = (enabled = true) =>
  useQuery({ queryKey: [...SETTINGS_KEY, "harnesses"], queryFn: () => api.op<OpHarnessShow>("harness.show"), ...READ, enabled });

export const usePages = () => {
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });
  return { ...meta, pages: meta.data?.pages ?? ([] as PageView[]) };
};

export function settingsTabs(pages: readonly PageView[]): { to: string; label: string }[] {
  return [
    ...pages.map((page) => ({ to: `/settings/x/${page.id}`, label: page.title })),
    { to: "/settings/providers", label: "Providers" },
    { to: "/settings/models", label: "Models" },
    { to: "/settings/credentials", label: "Credentials" },
  ];
}

export const CATALOG_PAGE = 50;

/** The harness's answer to a search (its own matching; none: the harness of runs that name none): asked once a role's search opens,
 * each search kept for the page's life; the previous answer stays shown while the next comes. */
export const useCatalog = (query = "", harness?: string) =>
  useQuery({
    queryKey: [...CATALOG_KEY, harness ?? "", query],
    queryFn: () => api.op<OpModelCatalog>("catalog.models", { query, limit: CATALOG_PAGE, ...(harness !== undefined ? { harness } : {}) }),
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    gcTime: Infinity,
    refetchOnWindowFocus: false,
  });

export function useFreshLogin(): boolean | null {
  const session = useQuery({ queryKey: ["session-fresh"], queryFn: api.session, staleTime: 0, refetchOnMount: "always", refetchOnWindowFocus: false });
  if (session.data === undefined || session.isFetching) return session.isError ? false : null;
  const until = session.data.fresh_until;
  return until !== null && session.dataUpdatedAt < Date.parse(until);
}

/** Pass `{ reads: false }` for an operation sent through useOp: it asks them already. */
export function useSettingsRefresh(): (options?: { reads?: boolean; catalog?: boolean }) => void {
  const client = useQueryClient();
  return useCallback(
    ({ reads = true, catalog = false } = {}) => {
      if (reads) void client.invalidateQueries({ queryKey: SETTINGS_KEY });
      if (catalog) void client.invalidateQueries({ queryKey: CATALOG_KEY });
    },
    [client],
  );
}

export interface SecretOp {
  pending: boolean;
  error: unknown;
  run<T>(name: string, args: object): Promise<T | undefined>;
  reset(): void;
}

/** Not a react-query mutation, which keeps its variables (the key) in the query client: the key lives only in the
 * caller's form until sent, then in this function's argument. */
export function useSecretOp(): SecretOp {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const run = useCallback(async <T,>(name: string, args: object): Promise<T | undefined> => {
    setPending(true);
    setError(null);
    try {
      return await api.op<T>(name, args);
    } catch (failure) {
      setError(failure);
      return undefined;
    } finally {
      setPending(false);
    }
  }, []);
  const reset = useCallback(() => setError(null), []);
  return { pending, error, run, reset };
}
