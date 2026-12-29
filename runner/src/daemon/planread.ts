/**
 * A plan as pushed: its folder's files at a commit in agentd's own bare repository (`ls-tree`, then `cat-file blob`, as
 * the AGENTS.md read, `run/build.ts`), never the agents' trees. Only regular files are read, each one's size checked
 * before it is read; the names and contents go to the pure parser (`run/planfiles.ts`). Titles are returned raw: the
 * caller masks them (`postable`) before any post.
 */
import type { Git } from "../git.js";
import { MAX_PLAN_FILE_BYTES, PLAN_README, parsePlan, planNames, type ParsedPlan } from "../run/planfiles.js";

/** A read plan, with its files' texts (a phase's prompt quotes them back to the agent), or why it is not valid. */
export type PlanRead = { ok: true; plan: ParsedPlan; files: ReadonlyMap<string, string> } | { ok: false; why: string };

/** An `ls-tree -l -z` entry: mode, type, object, size ("-" for a tree), then the path after a tab. */
const ENTRY = /^([0-7]{6}) (blob|tree|commit) ([0-9a-f]{40,64}) +(-|[0-9]+)\t(.+)$/s;
const REGULAR = new Set(["100644", "100755"]);
const COMMIT = /^[0-9a-f]{7,64}$/;

interface Listed {
  mode: string;
  type: string;
  object: string;
  size: number;
}

/** The plan in `dir` at `commit`: parsed, or why it is not valid (one sentence a person reads). */
export async function readPlan(git: Pick<Git, "tryRun">, repoDir: string, commit: string, dir: string): Promise<PlanRead> {
  if (!COMMIT.test(commit)) return { ok: false, why: "The plan's commit could not be read." };
  const folder = dir.replace(/\/+$/, "");
  const listed = await git.tryRun(["ls-tree", "-l", "-z", commit, "--", `${folder}/`], { cwd: repoDir });
  if (listed.code !== 0 || listed.truncated === true) return { ok: false, why: "The plan's commit could not be read." };
  const entries = new Map<string, Listed>();
  for (const line of listed.stdout.split("\0")) {
    const match = ENTRY.exec(line);
    if (!match || !match[5]!.startsWith(`${folder}/`)) continue;
    const name = match[5]!.slice(folder.length + 1);
    if (name === "" || name.includes("/")) continue;
    entries.set(name, { mode: match[1]!, type: match[2]!, object: match[3]!, size: match[4] === "-" ? -1 : Number(match[4]) });
  }
  if (entries.size === 0) return { ok: false, why: `The plan's folder ${folder} is not in the pushed commit.` };
  const names = planNames(entries.keys());
  if (!names.ok) return names;
  const files = new Map<string, string>();
  for (const file of [PLAN_README, ...names.phases.map((phase) => phase.file)]) {
    const entry = entries.get(file)!;
    if (entry.type !== "blob" || !REGULAR.has(entry.mode)) return { ok: false, why: `${file} is not a regular file.` };
    if (!(entry.size >= 0) || entry.size > MAX_PLAN_FILE_BYTES) return { ok: false, why: `${file} is larger than ${MAX_PLAN_FILE_BYTES / 1024} KiB.` };
    const blob = await git.tryRun(["cat-file", "blob", entry.object], { cwd: repoDir, maxBuffer: MAX_PLAN_FILE_BYTES + 1 });
    if (blob.code !== 0 || blob.truncated === true) return { ok: false, why: `${file} could not be read.` };
    files.set(file, blob.stdout);
  }
  const parsed = parsePlan(files);
  return parsed.ok ? { ...parsed, files } : parsed;
}
