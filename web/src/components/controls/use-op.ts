import { useMutation, useQueryClient } from "@tanstack/react-query";

import { api } from "@/lib/api";

const AFFECTED = [["health"], ["live"], ["run"], ["runs"], ["settings"], ["task"], ["tasks"]] as const;

export interface OpCall {
  name: string;
  args?: object;
  /** "ask": an answer's proposal's plan or apply (its audit line says so). */
  via?: "ask";
}

/** Never retried. `{ reads: false }` for one that changes nothing (a plan step): reads are helper processes on the box. */
export function useOp<T>({ reads = true }: { reads?: boolean } = {}) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ name, args = {}, via }: OpCall) => api.op<T>(name, args, via === undefined ? {} : { via }),
    retry: false,
    onSettled: () => {
      if (!reads) return;
      for (const queryKey of AFFECTED) void client.invalidateQueries({ queryKey });
    },
  });
}
