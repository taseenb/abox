/**
 * The e2e goldens as text: a file for each test file (`golden/e2e/t-c.txt`), in it a `## TITLE` section for each case
 * and a line for each event, in this order for each box that the case started:
 *   L STAGE RUN THREAD [OUTCOME]     a ledger line (as JSON when it holds anything else)
 *   W METHOD PATH STATUS [BODY]      a write to GitHub's API
 *   W labels of OWNER/NAME           the five writes that make abox's labels, exactly those of `LABELS`
 *   P REF TREE SUBJECT               a branch on the remote
 *   S STATUS                         the final status.json
 * A case whose recording is an earlier case's of the same file says `same as: TITLE`.
 */
export interface Recording {
  ledger: unknown[];
  writes: unknown[];
  pushes: Array<{ ref: string; subject: string; tree: string }>;
  status: unknown;
}

type Fields = Record<string, unknown>;

const SAME = "same as: ";

const LABELS = [
  { color: "fbca04", description: "An abox run is active", name: "agent:working" },
  { color: "d93f0b", description: "Waiting for a person: answers, approval or a decision", name: "agent:waiting" },
  { color: "bfbfbf", description: "Paused; resume with /abox resume", name: "agent:paused" },
  { color: "1d76db", description: "Draft PR open; waiting for a human", name: "agent:review" },
  { color: "b60205", description: "Error or limit reached; needs a human", name: "agent:blocked" },
];

/** The five writes that make the labels of `repo`, as lines. */
export const labelLines = (repo: string): string[] => LABELS.map((label) => `W POST /repos/${repo}/labels 201 ${JSON.stringify(label)}`);

/** A box's recording as lines. Its objects' keys must be sorted: the text is what the goldens compare. */
export function renderRecording(recording: Recording): string {
  return [
    ...recording.ledger.map((line) => `L ${ledgerText(line)}`),
    ...withLabelsNamed(recording.writes.map((write) => `W ${writeText(write)}`)),
    ...recording.pushes.map((push) => `P ${push.ref} ${push.tree} ${push.subject}`),
    `S ${JSON.stringify(recording.status)}`,
  ].join("\n");
}

const holdsOnly = (value: unknown, keys: string[], optional: string): value is Fields =>
  !!value && typeof value === "object" && keys.every((key) => key in value) &&
  Object.keys(value).every((key) => keys.includes(key) || key === optional);

function ledgerText(line: unknown): string {
  if (!holdsOnly(line, ["stage", "run_id", "thread"], "outcome")) return JSON.stringify(line);
  return ["stage", "run_id", "thread", "outcome"].filter((key) => key in line).map((key) => word(line[key])).join(" ");
}

function writeText(write: unknown): string {
  if (!holdsOnly(write, ["method", "path", "status"], "body")) return JSON.stringify(write);
  const call = `${word(write.method)} ${word(write.path)} ${word(write.status)}`;
  return "body" in write ? `${call} ${JSON.stringify(write.body)}` : call;
}

/** A plain word as it is; anything else, an empty text or a number in quotes among it, as JSON. */
function word(value: unknown): string {
  if (typeof value === "string" && /^[^\s"{[]+$/.test(value) && !/^(?:-?\d.*|null|true|false)$/.test(value)) return value;
  return JSON.stringify(value);
}

function withLabelsNamed(lines: string[]): string[] {
  const out: string[] = [];
  for (let at = 0; at < lines.length; ) {
    const repo = /^W POST \/repos\/([^/ ]+\/[^/ ]+)\/labels /.exec(lines[at] as string)?.[1];
    if (repo !== undefined && labelLines(repo).every((line, i) => lines[at + i] === line)) {
      out.push(`W labels of ${repo}`);
      at += LABELS.length;
    } else {
      out.push(lines[at] as string);
      at += 1;
    }
  }
  return out;
}

/** A golden file's recordings by their cases' titles. */
export function readGoldens(text: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const section of text.split(/^## /m).slice(1)) {
    const end = section.indexOf("\n");
    const title = section.slice(0, end);
    const body = section.slice(end + 1).trimEnd();
    out.set(title, body.startsWith(SAME) ? (out.get(body.slice(SAME.length)) ?? body) : body);
  }
  return out;
}

export function writeGoldens(goldens: ReadonlyMap<string, string>): string {
  const first = new Map<string, string>();
  return [...goldens].map(([title, body]) => {
    const same = first.get(body);
    if (same === undefined) first.set(body, title);
    return `## ${title}\n${same === undefined ? body : SAME + same}\n`;
  }).join("\n");
}

/** Where `recording` differs from `golden`: `-` the golden's lines, `+` the recording's, each long one cut to its difference. */
export function difference(golden: string, recording: string): string {
  const a = golden.split("\n");
  const b = recording.split("\n");
  // the most lines that `a` from i on and `b` from j on have in common, in order
  const common = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0));
  const shared = (i: number, j: number): number => common[i]?.[j] ?? 0;
  const equal = (i: number, j: number): boolean => i < a.length && j < b.length && a[i] === b[j];
  for (let i = a.length - 1; i >= 0; i -= 1) {
    for (let j = b.length - 1; j >= 0; j -= 1) {
      (common[i] as number[])[j] = equal(i, j) ? shared(i + 1, j + 1) + 1 : Math.max(shared(i + 1, j), shared(i, j + 1));
    }
  }
  const out: string[] = [];
  for (let i = 0, j = 0; i < a.length || j < b.length; ) {
    if (equal(i, j)) {
      i += 1;
      j += 1;
      continue;
    }
    const gone: string[] = [];
    const come: string[] = [];
    const line = i + 1;
    while ((i < a.length || j < b.length) && !equal(i, j)) {
      if (j >= b.length || (i < a.length && shared(i + 1, j) >= shared(i, j + 1))) gone.push(a[i++] as string);
      else come.push(b[j++] as string);
    }
    out.push(`line ${line}:`);
    if (gone.length === come.length) gone.forEach((was, at) => out.push(...around(was, come[at] as string)));
    else out.push(...gone.map((was) => `- ${was}`), ...come.map((is) => `+ ${is}`));
  }
  return out.join("\n");
}

const BEFORE = 60;
const SHOWN = 240;

function around(was: string, is: string): string[] {
  let at = 0;
  while (at < was.length && was[at] === is[at]) at += 1;
  const from = at > BEFORE ? at - BEFORE : 0;
  const cut = (text: string): string => `${from > 0 ? "…" : ""}${text.slice(from, from + SHOWN)}${text.length > from + SHOWN ? "…" : ""}`;
  return [`- ${cut(was)}`, `+ ${cut(is)}`];
}
