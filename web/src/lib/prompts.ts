import { useQuery } from "@tanstack/react-query";

import type { OpPrompts } from "@api/types";

import { api } from "./api";
import { SETTINGS_KEY } from "./settings";

/** A module of its own: the Overview is in the entry, config.ts is not. */
export const usePrompts = (staleTime = 30_000) =>
  useQuery({ queryKey: [...SETTINGS_KEY, "config", "prompts"], queryFn: () => api.op<OpPrompts>("prompts.list"), staleTime, refetchOnWindowFocus: false });
