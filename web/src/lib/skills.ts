import { useQuery } from "@tanstack/react-query";

import type { OpSkill, OpSkillsState } from "@api/types";

import { api } from "@/lib/api";

/** The skills store, read only here: the CLI's abox skills changes it. */
export const useSkills = () =>
  useQuery({ queryKey: ["config", "skills"], queryFn: () => api.op<OpSkillsState>("skills.state"), staleTime: 30_000, refetchOnWindowFocus: false });

export interface SkillRow {
  name: string;
  description: string;
  owner: string;
  source: string;
  sync: string;
}

/** A row per skill: whose it is, where it came from, and whether the box holds what abox wrote (a hand edit is not; no
 * file at all is a missing folder, in `abox skills list`'s words). */
export function skillRows(state: OpSkillsState): SkillRow[] {
  return state.skills.map((s: OpSkill) => ({
    name: s.name,
    description: s.description,
    owner: s.owner.startsWith("ext:") ? `extension ${s.owner.slice(4)}` : "yours",
    source: s.source || "unknown",
    sync: s.in_sync ? "in sync" : Object.keys(s.files).length === 0 ? "no folder on the box" : "changed on the box",
  }));
}
