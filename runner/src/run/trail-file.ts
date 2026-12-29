import { isAbsolute, posix } from "node:path";

/** Where a run works: its folder, and the folder of each of its repositories in it ("" where it has the one). */
export interface TrailTree {
  dir: string;
  members: readonly { repo: string; folder: string }[];
}

/** A file of one of the run's repositories (`member`, its slug), from that repository's root. */
interface CallFile {
  member: string;
  path: string;
}

const FILE_TOOLS = /^(?:read|edit|write|patch|multiedit|notebookedit)$/i;
const FIELDS = ["path", "filePath", "file_path", "notebook_path"];
const PATH_CHARS_MAX = 300;

/**
 * The file a tool call is on. Null where the tool is on no file or its path is not inside one of the run's own
 * repositories: a path elsewhere on the box is never written. Text only, never opened: a link in the tree is not followed.
 */
export function fileOfCall(name: string, input: unknown, tree: TrailTree): CallFile | null {
  if (!FILE_TOOLS.test(name) || input === null || typeof input !== "object") return null;
  const named = FIELDS.map((field) => (input as Record<string, unknown>)[field]).find((value) => typeof value === "string");
  if (typeof named !== "string" || named === "" || /[\u0000-\u001f\u007f]/.test(named)) return null;
  // a home, not the run's folder
  if (named === "~" || named.startsWith("~/")) return null;
  const inside = posix.relative(tree.dir, isAbsolute(named) ? posix.normalize(named) : posix.join(tree.dir, named));
  for (const { repo, folder } of tree.members) {
    const path = folder === "" ? inside : inside.startsWith(`${folder}/`) ? inside.slice(folder.length + 1) : "";
    if (path !== "" && path !== ".." && !path.startsWith("../") && path.length <= PATH_CHARS_MAX) return { member: repo, path };
  }
  return null;
}
