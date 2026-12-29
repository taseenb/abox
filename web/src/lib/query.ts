import { QueryClient } from "@tanstack/react-query";

import { ApiFailure } from "./api";

/** One retry for a transient failure; none for an answer that will not change (no session, no such run, a short id that
 * names several, a bad parameter). */
export const shouldRetry = (count: number, error: unknown): boolean => {
  if (error instanceof ApiFailure && (error.kind === "unauthorized" || error.kind === "rate-limited" || error.status === 400 || error.status === 404 || error.status === 409)) return false;
  return count < 1;
};

export function makeQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: shouldRetry, staleTime: 1000, refetchOnWindowFocus: true } } });
}
