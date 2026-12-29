import type { TreeFile, TreeFiles } from "../workspace-proto.js";

/**
 * What agentd saw of a run's files, as records of its trail: `tree`, a repository's files where the run starts,
 * and `files`, each time some have changed since the record before. Names and numbers of lines, for the drawing.
 */

/** Of each of the run's repositories: whether its `tree` is written, and its changed files as the last records say. */
export type FilesSeen = Map<string, { tree: boolean; files: Map<string, string> }>;

type Obj = Record<string, unknown>;

/** The web server serves a record of at most 8 KiB and 50 items (`observe/trail.ts`): more go in the next one. */
const [ITEMS, CHARS] = [40, 6000];

export function seenOf(seen: FilesSeen, member: string): { tree: boolean; files: Map<string, string> } {
  const known = seen.get(member) ?? { tree: false, files: new Map<string, string>() };
  seen.set(member, known);
  return known;
}

const wordOf = ({ how, added, removed }: Omit<TreeFile, "path">): string => JSON.stringify([how, added, removed]);

/** A record read back, when agentd starts again. */
export function readBack(seen: FilesSeen, record: Obj): void {
  if (typeof record.member !== "string") return;
  const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
  if (record.kind === "tree") seenOf(seen, record.member).tree = true;
  if (record.kind !== "files") return;
  const { files } = seenOf(seen, record.member);
  for (const file of list(record.files) as TreeFile[]) if (typeof file?.path === "string") files.set(file.path, wordOf(file));
  for (const path of list(record.gone)) files.delete(String(path));
}

function chunks<T>(items: readonly T[]): T[][] {
  const out: T[][] = [];
  let chars = 0;
  for (const item of items) {
    const size = JSON.stringify(item).length + 1;
    const last = out[out.length - 1];
    if (last === undefined || last.length >= ITEMS || chars + size > CHARS) {
      out.push([item]);
      chars = size;
    } else {
      last.push(item);
      chars += size;
    }
  }
  return out;
}

/** The records of what is new in `found`, none when nothing is. `clean`: false for a name that the trail may not hold. */
export function filesRecords(seen: FilesSeen, member: string, found: TreeFiles, clean: (path: string) => boolean): Obj[] {
  const known = seenOf(seen, member);
  const records: Obj[] = [];
  if (found.tree && !known.tree) {
    const paths = found.tree.paths.filter(clean);
    const more = found.tree.more + found.tree.paths.length - paths.length;
    for (const some of paths.length ? chunks(paths) : [[]]) records.push({ kind: "tree", member, paths: some, more });
    known.tree = true;
  }
  const files = found.files.filter(({ path }) => clean(path));
  const more = found.more + found.files.length - files.length;
  const now = new Map(files.map((file) => [file.path, wordOf(file)]));
  const fresh = files.filter(({ path }) => known.files.get(path) !== now.get(path));
  const gone = [...known.files.keys()].filter((path) => !now.has(path));
  for (const some of chunks(fresh)) records.push({ kind: "files", member, files: some.map(({ path, how, added, removed }) => ({ path, how, added, removed })), more });
  for (const some of chunks(gone)) records.push({ kind: "files", member, files: [], gone: some, more });
  known.files = now;
  return records;
}
