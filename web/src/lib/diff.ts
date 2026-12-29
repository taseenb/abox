/** Drawn as text: this only classes lines, it never builds markup. */

export type DiffLineKind = "add" | "del" | "hunk" | "meta" | "context";

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
}

export interface DiffFile {
  path: string;
  lines: DiffLine[];
  added: number;
  removed: number;
}

const HEADER = "diff --git ";

const unprefix = (side: string): string => {
  const plain = side.startsWith('"') && side.endsWith('"') && side.length > 1 ? side.slice(1, -1) : side;
  return /^[ab]\//.test(plain) ? plain.slice(2) : plain;
};

function headerPath(line: string): string {
  const rest = line.slice(HEADER.length);
  const b = rest.lastIndexOf(" b/");
  const quoted = rest.lastIndexOf(' "b/');
  const at = Math.max(b, quoted);
  return at >= 0 ? unprefix(rest.slice(at + 1)) : rest;
}

function classify(line: string, inHunk: boolean): DiffLineKind {
  if (line.startsWith("@@")) return "hunk";
  if (!inHunk) return "meta";
  if (line.startsWith("+")) return "add";
  if (line.startsWith("-")) return "del";
  if (line.startsWith("\\")) return "meta";
  return "context";
}

export function parseDiff(text: string): DiffFile[] {
  const lines = text.split("\n");
  if (lines[lines.length - 1] === "") lines.pop();
  const files: DiffFile[] = [];
  let file: DiffFile | null = null;
  let inHunk = false;
  let named = false;
  for (const line of lines) {
    if (line.startsWith(HEADER)) {
      file = { path: headerPath(line), lines: [], added: 0, removed: 0 };
      files.push(file);
      inHunk = false;
      named = false;
    } else if (file === null) {
      file = { path: "", lines: [], added: 0, removed: 0 };
      files.push(file);
    }
    const kind = classify(line, inHunk);
    if (kind === "hunk") inHunk = true;
    if (!inHunk && line.startsWith("+++ ") && !line.endsWith("/dev/null")) {
      file.path = unprefix(line.slice(4));
      named = true;
    } else if (!inHunk && !named && line.startsWith("--- ") && !line.endsWith("/dev/null")) {
      file.path = unprefix(line.slice(4));
    }
    if (kind === "add") file.added += 1;
    if (kind === "del") file.removed += 1;
    file.lines.push({ kind, text: line });
  }
  return files.filter((f) => f.path !== "" || f.lines.some((l) => l.text.trim() !== ""));
}
