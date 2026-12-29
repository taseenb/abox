import { useQuery } from "@tanstack/react-query";

import type {
  OpCandidates,
  OpConfigBackup,
  OpConfigDeployed,
  OpConfigRead,
  OpConfigSyncState,
  OpExtensions,
  OpExtStatus,
  OpInspected,
  OpPeopleList,
  OpPromptBackups,
  OpProjects,
  OpPromptText,
  OpRepos,
  OpValues,
} from "@api/types";

import { api } from "./api";
import { SETTINGS_KEY } from "./settings";

/** Under the Settings key, so a write through useOp asks them again; what asks the repo host does not. */

const READ = { staleTime: 30_000, refetchOnWindowFocus: false } as const;
const CONFIG = [...SETTINGS_KEY, "config"] as const;

export { usePrompts } from "./prompts";

export const useConfigFile = () => useQuery({ queryKey: [...CONFIG, "read"], queryFn: () => api.op<OpConfigRead>("config.read"), ...READ });
export const useBackups = (enabled = true) =>
  useQuery({ queryKey: [...CONFIG, "backups"], queryFn: () => api.op<OpConfigBackup[]>("config.backups"), enabled, ...READ });
export const useDeployed = () => useQuery({ queryKey: [...CONFIG, "deployed"], queryFn: () => api.op<OpConfigDeployed>("config.deployed"), ...READ });
export const useConfigSync = () => useQuery({ queryKey: [...CONFIG, "sync"], queryFn: () => api.op<OpConfigSyncState>("config.state"), ...READ });
export const useRepos = () => useQuery({ queryKey: [...CONFIG, "repos"], queryFn: () => api.op<OpRepos>("repos.list"), ...READ });
export const useProjects = (enabled = true) => useQuery({ queryKey: [...CONFIG, "projects"], queryFn: () => api.op<OpProjects>("projects.list"), enabled, ...READ });
export const usePeople = () => useQuery({ queryKey: [...CONFIG, "people"], queryFn: () => api.op<OpPeopleList>("people.list"), ...READ });
export const useValues = (repo: string) =>
  useQuery({ queryKey: [...CONFIG, "values", repo], queryFn: () => api.op<OpValues>("secret.list", { repo }), ...READ });
export const useExtensions = () => useQuery({ queryKey: [...CONFIG, "ext"], queryFn: () => api.op<OpExtensions>("ext.list"), ...READ });
export const useExtStatus = () => useQuery({ queryKey: [...CONFIG, "ext-status"], queryFn: () => api.op<OpExtStatus>("ext.status"), ...READ });
export const usePrompt = (name: string) =>
  useQuery({ queryKey: ["prompt", name], queryFn: () => api.op<OpPromptText>("prompts.read", { name }), staleTime: Infinity, gcTime: 0, refetchOnWindowFocus: false });

export const usePromptBackups = (name: string, enabled: boolean) =>
  useQuery({ queryKey: [...CONFIG, "prompt-backups", name], queryFn: () => api.op<OpPromptBackups>("prompts.backups", { name }), enabled, ...READ });

export const useCandidates = () =>
  useQuery({ queryKey: ["repos-candidates"], queryFn: () => api.op<OpCandidates>("repos.candidates"), staleTime: 300_000, refetchOnWindowFocus: false });

export const useInspect = (slug: string | null) =>
  useQuery({
    queryKey: ["repos-inspect", slug],
    queryFn: () => api.op<OpInspected>("repos.inspect", { slug }),
    enabled: slug !== null,
    staleTime: 300_000,
    refetchOnWindowFocus: false,
  });

/** Drawn as text: the source's words are untrusted. */
export function sourceLine(src: { kind: string; location: string; ref?: string | undefined; commit?: string | undefined; path?: string | undefined }): string {
  if (src.kind === "zip") return `a zip: ${src.location}`;
  if (src.kind === "dir") return `a folder: ${src.location}`;
  const where = src.location.replace(/^https?:\/\//, "").replace(/\.git$/, "");
  const ref = src.ref !== undefined && src.ref !== "" ? ` @ ${src.ref}` : "";
  const path = src.path !== undefined && src.path !== "" ? `, folder ${src.path}` : "";
  const commit = src.commit !== undefined && src.commit !== "" ? `, ${src.commit.slice(0, 7)}` : "";
  return `${src.kind} ${where}${ref}${path}${commit}`;
}

export const shortDigest = (digest: string): string => digest.replace(/^sha256:/, "").slice(0, 12);

export const linesOf = (text: string): string[] =>
  text
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");

/** What changed on the box since the last `abox config sync` (the web UI's writes, `model set`): the admin's copy is
 * behind until they sync. null when nothing did, or before the first sync. */
export function syncNote(state: OpConfigSyncState): string | null {
  if (state.synced === null || state.changed.length === 0) return null;
  const shown = state.changed.slice(0, 3).join(", ");
  const more = state.changed.length > 3 ? ` and ${state.changed.length - 3} more` : "";
  return `Changed on the box since the last sync: ${shown}${more}. Run abox config sync on your computer to bring the changes to your copy.`;
}
