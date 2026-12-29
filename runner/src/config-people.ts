/**
 * `people`: who may act on the box. The box's list at the top level; a project's own list replaces it for the project's
 * repositories. The rules are box.Validate's (`configpeople.go`).
 */

export interface Person {
  name: string;
  /**
   * `<source>:<handle>` (the source's name for the person, its login), compared without case; then `#<account>` when the
   * entry is fixed to one account (the source's `person.account`): another account that takes the handle is refused.
   */
  ids: string[];
}

/** A source of a-z, 0-9 and -; a handle of 1 to 100 printable characters without spaces or `#`; an account (box.ValidPersonID). */
const ID = /^[a-z0-9][a-z0-9-]*:(?:(?!#)[\p{L}\p{M}\p{N}\p{P}\p{S}]){1,100}(?:#[A-Za-z0-9._-]{1,64})?$/u;

/** An id without its account, in lower case, and its account. */
function parts(id: string): { key: string; account?: string } {
  const [handle = "", account] = id.split("#");
  return { key: handle.toLowerCase(), ...(account !== undefined ? { account } : {}) };
}

/** Go's unicode.IsPrint: letters, marks, numbers, punctuation, symbols and the ASCII space. */
const PRINTABLE = /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]+$/u;

/**
 * The code host's name for a deleted account, and its source's for an edit's editor it cannot tell. Listed, it would
 * admit them all: box.Validate refuses it (`GhostID`), and a list that holds it anyway (a hand-edited file) is read
 * without it.
 */
const GHOST = "github:ghost";

/** The list at `at`, `[]` when absent; an id listed twice (without case) is refused, `GHOST` left out (logged). */
export function peopleFrom(raw: unknown, at: string): Person[] {
  if (raw === undefined) return [];
  if (!Array.isArray(raw)) throw new Error(`${at} must be a list`);
  const seen = new Map<string, string>();
  return raw.map((entry, index) => personFrom(entry, `${at}[${index}]`, seen));
}

function personFrom(raw: unknown, at: string, seen: Map<string, string>): Person {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error(`${at} must be an object`);
  const entry = raw as Record<string, unknown>;
  const name = entry.name;
  if (typeof name !== "string" || [...name].length < 1 || [...name].length > 64 || !PRINTABLE.test(name)) {
    throw new Error(`${at}.name must be 1 to 64 printable characters`);
  }
  if (!Array.isArray(entry.ids) || entry.ids.length === 0) throw new Error(`${at}.ids must be a list of one or more ids`);
  const ids = entry.ids.map((id, index) => {
    const path = `${at}.ids[${index}]`;
    if (typeof id !== "string" || !ID.test(id)) {
      throw new Error(`${path} must be <source>:<handle> (a source of a-z, 0-9 and -, a handle of 1 to 100 characters without spaces), and #<account> after it when it is fixed to one`);
    }
    const { key } = parts(id);
    const first = seen.get(key);
    if (first !== undefined) throw new Error(`${path} repeats ${first}`);
    seen.set(key, path);
    return id;
  });
  const kept = ids.filter((id) => parts(id).key !== GHOST);
  if (kept.length < ids.length) {
    // on stderr, which the journal keeps as well: a tool that loads the config keeps its stdout clean
    process.stderr.write(`${JSON.stringify({ ts: new Date().toISOString(), level: "warn", msg: `${GHOST} names a deleted account and cannot be listed: left out`, at: `${at}.ids` })}\n`);
  }
  return { name, ids: kept };
}

/** The list that applies to `repo`: its project's when the project has one, else the box's. A removed project whose last run still works (`draining`) admits nobody. */
export function peopleFor(
  config: { people: readonly Person[]; projects: ReadonlyArray<{ repos: readonly string[]; people?: readonly Person[]; draining?: true }> },
  repo: string,
): readonly Person[] {
  const slug = repo.toLowerCase();
  const project = (config.projects ?? []).find((entry) => !entry.draining && entry.repos.some((member) => member.toLowerCase() === slug));
  return project?.people ?? config.people;
}

/** The list's entry for `<source>:<id>`, without case, and the account that it is fixed to; none: the person is not listed. */
export function entryOf(people: readonly Person[], source: string, id: string): { account?: string } | undefined {
  const wanted = `${source}:${id}`.toLowerCase();
  return people.flatMap((person) => person.ids.map(parts)).find((entry) => entry.key === wanted);
}
