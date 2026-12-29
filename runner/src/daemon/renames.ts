/**
 * A project's rename (`abox project rename`): the configuration names the project anew, and the apply leaves the rename
 * in root's renames file (`/etc/abox/project-renames.json`, `{renames: [{from, to, at}]}`) before agentd's reload. At
 * its start and at each reload, a thread record that names a project the configuration does not hold follows the
 * renames, in order, to its name now: its later comments find their project. Runs and the ledger keep the name they
 * had.
 */
import { readFileSync } from "node:fs";
import { errorMessage } from "../util.js";
import { projectNamed } from "../units.js";
import type { Deps } from "./deps.js";

export interface ProjectRename {
  from: string;
  to: string;
}

/** The file's renames in order; none when it is absent or does not parse (a line not a rename is skipped). */
export function readProjectRenames(path: string): ProjectRename[] {
  let doc: unknown;
  try {
    doc = JSON.parse(readFileSync(path, "utf8"));
  } catch {
    return [];
  }
  const list = (doc as { renames?: unknown } | null)?.renames;
  if (!Array.isArray(list)) return [];
  return list.flatMap((entry: unknown) => {
    const { from, to } = (entry ?? {}) as { from?: unknown; to?: unknown };
    return typeof from === "string" && typeof to === "string" && from !== "" && to !== "" ? [{ from, to }] : [];
  });
}

/** The name `name` has now: the renames followed in order, when it names no configured project; null when none does. */
function renamedTo(d: Pick<Deps, "config">, renames: readonly ProjectRename[], name: string): string | null {
  if (projectNamed(d.config, name)) return null;
  let now = name;
  for (const rename of renames) if (rename.from === now) now = rename.to;
  return now !== name && projectNamed(d.config, now) ? now : null;
}

/** Each thread record whose project was renamed names the project's name now; saved once. */
export function followRenames(d: Deps): void {
  let renames: ProjectRename[];
  try {
    renames = d.projectRenames?.() ?? [];
  } catch (error) {
    d.log({ level: "warn", msg: "could not read the projects' renames", error: errorMessage(error) });
    return;
  }
  if (renames.length === 0) return;
  let changed = 0;
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (record.project === undefined) continue;
    const now = renamedTo(d, renames, record.project);
    if (now === null) continue;
    d.log({ level: "info", msg: "a thread follows its project's rename", thread: key, from: record.project, to: now });
    record.project = now;
    record.unit = { name: now, layout: "nested" };
    changed += 1;
  }
  if (changed > 0) d.state.save();
}
