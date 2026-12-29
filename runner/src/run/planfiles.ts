/**
 * The plan folder: its name, and its files read as the core reads them. Pure: the files come
 * from `daemon/planread.ts` (the pushed commit in agentd's own repository). A plan file is the model's text: the core
 * reads only the file names, each phase's `# ` title and checkbox counts, and the README's estimate, each bounded and
 * validated. Nothing in a plan is ever run or read as a verb. Titles are returned raw: the caller masks them
 * (`postable`) before any post.
 */
import { titleSlug } from "./branch.js";

/** The bounds: phases a plan, bytes a file, checkboxes a phase, a title's characters, the estimate (USD). */
export const MAX_PLAN_PHASES = 12;
export const MAX_PLAN_FILE_BYTES = 64 * 1024;
export const MAX_PLAN_BOXES = 200;
export const MAX_PLAN_TITLE = 80;
const MAX_PLAN_NAME = 40;
export const MAX_PLAN_ESTIMATE = 500;
/** The folder's slug, from the title as the branch's (`run/branch.ts`). */
const PLAN_SLUG_MAX = 40;

export const PLAN_README = "README.md";
/** A phase file's name: `phase-<N>-<name>.md`, N from 1 to 12 with no leading zero, the name at most 40 of a-z, 0-9, `-`. */
export const PHASE_FILE = /^phase-([1-9][0-9]?)-([a-z0-9-]{1,40})\.md$/;

/** A checkbox line: `- [ ] item`, `* [x] item` (`X` ticked too), indented or not. */
const BOX = /^\s*[-*] \[( |x|X)\] \S/;
const TITLE = /^# (.*)$/;
const BUDGET_LINE = /^\s*Budget:/;
const BUDGET = /^\s*Budget:\s*\$([0-9]+)\s*$/;

interface PlanPhase {
  file: string;
  n: number;
  title: string;
  done: number;
  total: number;
}

export interface ParsedPlan {
  /** The README's `Budget: $N` (whole dollars, 1 to 500); none: no estimate. */
  estimate?: number;
  phases: PlanPhase[];
}

export type PlanResult = { ok: true; plan: ParsedPlan } | { ok: false; why: string };

/** The plan's folder: `<folder>/<issue number>-<slug>`, the slug from the title (40 characters at most, whole words). */
export function planDir(folder: string, issueNumber: number, title: string): string {
  const slug = titleSlug(title, PLAN_SLUG_MAX);
  return `${folder.replace(/\/+$/, "")}/${issueNumber}${slug ? `-${slug}` : ""}`;
}

/** A name a person may read back in `why`: a plain file name; anything else is "a file". */
const shown = (name: string): string => (/^[A-Za-z0-9._-]{1,80}$/.test(name) ? name : "a file");

/**
 * The names a plan reads, in phase order: `README.md` and the phase files. Other names are not the plan's and are
 * left alone; a name that starts `phase-` must be a phase file's. Checked before any file is read.
 */
export function planNames(names: Iterable<string>): { ok: true; phases: Array<{ file: string; n: number; name: string }> } | { ok: false; why: string } {
  let readme = false;
  const phases: Array<{ file: string; n: number; name: string }> = [];
  for (const file of names) {
    if (file === PLAN_README) {
      readme = true;
      continue;
    }
    if (!file.startsWith("phase-")) continue;
    const match = PHASE_FILE.exec(file);
    const n = match ? Number(match[1]) : 0;
    if (!match || n > MAX_PLAN_PHASES) {
      return { ok: false, why: `The name of ${shown(file)} is not phase-N-NAME.md, with N from 1 to ${MAX_PLAN_PHASES} and NAME at most ${MAX_PLAN_NAME} of a-z, 0-9 and -.` };
    }
    if (phases.some((phase) => phase.n === n)) return { ok: false, why: `The plan has two files for phase ${n}.` };
    phases.push({ file, n, name: match[2]! });
  }
  if (!readme) return { ok: false, why: "The plan has no README.md." };
  if (phases.length === 0) return { ok: false, why: "The plan has no phase file (phase-1-NAME.md)." };
  if (phases.length > MAX_PLAN_PHASES) return { ok: false, why: `The plan has more than ${MAX_PLAN_PHASES} phases.` };
  phases.sort((a, b) => a.n - b.n);
  const gap = phases.findIndex((phase, index) => phase.n !== index + 1);
  if (gap >= 0) return { ok: false, why: `The plan has no file for phase ${gap + 1}: the phases are numbered from 1 with no gap.` };
  return { ok: true, phases };
}

/** A file's lines, with no carriage return. */
const linesOf = (text: string): string[] => text.split(/\r?\n/);

/** The first `# ` line's text, trimmed and cut at 80 characters; none (or empty): the file's name. */
function titleOf(lines: readonly string[], name: string): string {
  for (const line of lines) {
    const match = TITLE.exec(line);
    if (!match) continue;
    const title = match[1]!.replace(/[\u0000-\u001f\u007f]/g, " ").trim();
    if (title !== "") return [...title].slice(0, MAX_PLAN_TITLE).join("");
    break;
  }
  return name;
}

/** The README's first `Budget:` line: `Budget: $N`, N a whole number 1 to 500; anything else, no estimate. */
function estimateOf(lines: readonly string[]): number | undefined {
  const line = lines.find((entry) => BUDGET_LINE.test(entry));
  const match = line === undefined ? null : BUDGET.exec(line);
  const usd = match ? Number(match[1]) : NaN;
  return Number.isSafeInteger(usd) && usd >= 1 && usd <= MAX_PLAN_ESTIMATE ? usd : undefined;
}

/** The plan's files by name: valid, its phases in order with their titles and counts; else why, one sentence. */
export function parsePlan(files: ReadonlyMap<string, string>): PlanResult {
  const names = planNames(files.keys());
  if (!names.ok) return names;
  for (const file of [PLAN_README, ...names.phases.map((phase) => phase.file)]) {
    if (Buffer.byteLength(files.get(file)!, "utf8") > MAX_PLAN_FILE_BYTES) return { ok: false, why: `${file} is larger than ${MAX_PLAN_FILE_BYTES / 1024} KiB.` };
  }
  const phases: PlanPhase[] = [];
  for (const { file, n, name } of names.phases) {
    const lines = linesOf(files.get(file)!);
    let done = 0;
    let total = 0;
    for (const line of lines) {
      const box = BOX.exec(line);
      if (!box) continue;
      total += 1;
      if (box[1] !== " ") done += 1;
    }
    if (total === 0) return { ok: false, why: `${file} has no checkbox (a line such as "- [ ] the item").` };
    if (total > MAX_PLAN_BOXES) return { ok: false, why: `${file} has more than ${MAX_PLAN_BOXES} checkboxes.` };
    phases.push({ file, n, title: titleOf(lines, name), done, total });
  }
  const estimate = estimateOf(linesOf(files.get(PLAN_README)!));
  return { ok: true, plan: { ...(estimate !== undefined ? { estimate } : {}), phases } };
}
