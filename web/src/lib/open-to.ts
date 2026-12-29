/**
 * `abox web --open PATH`: the login link's fragment carries `to=PATH` (a URI component), which the page opens after the
 * login. Only four pages, checked with the CLI's rule (cli/internal/cmds/webcmd/open.go): a task's page (`/tasks/KEY`,
 * the start comment's follow command), an extension's op form with its args filled
 * (`/config/extensions?op=ID.NAME&ID.NAME.ARG=VALUE…`), an extension's page (`/settings/x/ID`) and the boxes
 * (`/config/boxes`), where the client's own service comes back to.
 */

/**
 * The history state of the entry the login's `to` opened (bootSession sets it): the op form opens from the query only
 * there, so a link to `/config/extensions?op=…` from anywhere else shows the list, not a filled form.
 */
export const OPENED_BY_LOGIN = "abox-web-open";

const ID = /^[a-z][a-z0-9-]{1,31}$/;
const NAME = /^[a-z][a-z0-9_]{0,31}$/;
const MAX = 2048;
/** A task's key: one segment encoded as a URI component, no raw "/", "?" or "#". */
const TASK_KEY = /^(?:[A-Za-z0-9\-_.!~*'()]|%[0-9A-Fa-f]{2})+$/;
const CONTROL = /\p{Cc}/u;

/** The op form's link: the op (ID.NAME) and its args' values as given (the form checks each). */
export interface OpLink {
  op: string;
  args: Record<string, string>;
}

/** The op form's query (`?op=ID.NAME&ID.NAME.ARG=VALUE…`), or null when it is not one. */
export function opLinkOf(search: string): OpLink | null {
  const params = new URLSearchParams(search);
  const ops = params.getAll("op");
  const op = ops[0] ?? "";
  const dot = op.indexOf(".");
  if (ops.length !== 1 || dot < 0 || !ID.test(op.slice(0, dot)) || !NAME.test(op.slice(dot + 1))) return null;
  const args: Record<string, string> = {};
  for (const key of new Set(params.keys())) {
    if (key === "op") continue;
    const values = params.getAll(key);
    const arg = key.startsWith(`${op}.`) ? key.slice(op.length + 1) : "";
    if (!NAME.test(arg) || values.length !== 1) return null;
    args[arg] = values[0] ?? "";
  }
  return { op, args };
}

/** A task's page's key (`/tasks/KEY`): one encoded segment, decoded to SOURCE:THREAD (both set), no control char. */
function isTaskKey(encoded: string): boolean {
  if (!TASK_KEY.test(encoded)) return false;
  let key: string;
  try {
    key = decodeURIComponent(encoded);
  } catch {
    return false;
  }
  const colon = key.indexOf(":");
  return colon > 0 && colon < key.length - 1 && !CONTROL.test(key);
}

/** The fragment's `to`, decoded, when it is one of the four pages; null for any other (the login works without it). */
export function openPathOf(raw: string): string | null {
  let path: string;
  try {
    path = decodeURIComponent(raw);
  } catch {
    return null;
  }
  if (path.length > MAX || !path.startsWith("/") || path.startsWith("//")) return null;
  if (path.startsWith("/tasks/")) return isTaskKey(path.slice("/tasks/".length)) ? path : null;
  if (path.includes("#")) return null;
  const at = path.indexOf("?");
  const pathname = at < 0 ? path : path.slice(0, at);
  const search = at < 0 ? "" : path.slice(at);
  const page = /^\/settings\/x\/([^/]*)$/.exec(pathname);
  if (page !== null) return search === "" && ID.test(page[1] ?? "") ? path : null;
  if (pathname === "/config/boxes") return search === "" ? path : null;
  return pathname === "/config/extensions" && opLinkOf(search) !== null ? path : null;
}
