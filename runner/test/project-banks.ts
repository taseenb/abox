// the one test vector both renders read for the projects' banks. PROJECT_TREES is the core's request as
// box.Config.ProjectTrees builds it (cli/internal/apply TestTheRenderRequestHoldsTheProjectsTrees): a project "demo"
// whose members are acme/web (its folder the short name) and acme/scratch (its folder acme__scratch, as the short name
// scratch is the project's own folder); PROJECT_MAP is the map the plugin's configuration must hold. resolve is Memory's
// plugin's own resolution of a folder through that map.
import { normalize, sep } from "node:path";

export const WORKSPACE = "/home/agents/workspace";
export const PROJECTS = { key: "mapPathToBank", bank: "coding-agent::{name}" };

const MEMBERS: [folder: string, clone: string][] = [["web", "acme__web"], ["acme__scratch", "acme__scratch"]];

export const PROJECT_TREES = [0, 1, 2, 3].flatMap((k) => {
  const root = `${WORKSPACE}/project.demo@${k}`;
  return [{ path: root, name: "project.demo" }, ...MEMBERS.map(([folder, clone]) => ({ path: `${root}/${folder}`, name: clone }))];
});

export const PROJECT_MAP: Record<string, string> = Object.fromEntries(
  PROJECT_TREES.map((t) => [t.path, t.name.startsWith("project.") ? "coding-agent::project.demo" : `coding-agent::${t.name}`]));

// isWithin and mapLookup: copied from @vectorize-io/hindsight-coding-agents 0.10.1 (the manifest's pinned tarball,
// dist/opencode2.js), configuredDir without its ~ expansion (every path here is absolute) and isWithin without its
// Windows case.
function configuredDir(dir: string): string {
  return normalize(dir).replace(new RegExp(`\\${sep}+$`), "");
}
function isWithin(directory: string, configured: string): boolean {
  directory = directory.normalize("NFC");
  configured = configured.normalize("NFC");
  return directory === configured || directory.startsWith(configured + sep);
}
function mapLookup(map3: Record<string, string>, directory: string): string | undefined {
  const cwd = normalize(directory);
  let best: { len: number; value: string } | undefined;
  for (const [dir, value] of Object.entries(map3)) {
    const p = configuredDir(dir);
    if (isWithin(cwd, p)) {
      if (!best || p.length > best.len) best = { len: p.length, value };
    }
  }
  return best?.value;
}

/** The bank a session started in directory takes from the map (the plugin's first candidate, the folder itself). */
export function resolve(map: Record<string, string>, directory: string): string | undefined {
  return mapLookup(map, directory);
}

/** The resolutions both renders' maps must give: a slot root, a member folder, a file deep in a member, a repository alone. */
export const RESOLVED: [directory: string, bank: string | undefined][] = [
  [`${WORKSPACE}/project.demo@0`, "coding-agent::project.demo"],
  [`${WORKSPACE}/project.demo@3`, "coding-agent::project.demo"],
  [`${WORKSPACE}/project.demo@1/web`, "coding-agent::acme__web"],
  [`${WORKSPACE}/project.demo@2/web/src/deep/file.ts`, "coding-agent::acme__web"],
  [`${WORKSPACE}/project.demo@2/acme__scratch/x`, "coding-agent::acme__scratch"],
  [`${WORKSPACE}/project.demo@1/notes`, "coding-agent::project.demo"],
  [`${WORKSPACE}/project.demo@10`, undefined],
  [`${WORKSPACE}/acme__web@1`, undefined],
];
