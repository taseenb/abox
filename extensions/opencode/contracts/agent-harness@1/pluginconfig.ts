// What every harness's render does with an extension's plugin configuration: the request's shapes and the options that
// fill its text. A harness carries it in its kit (scripts/dev/kit.mjs).

export interface PluginConfigRequest {
  ext: string;
  name: string;
  /** ~/.ID/… in the agents' home. */
  target: string;
  /** The source: a JSON object's text. */
  content: string;
  /** The key for the repositories' trees. */
  trees?: string;
  /** The key for the project folders' map (each folder's absolute path to a name) and the name's form, {name} filled. */
  folders?: { key: string; name: string };
  options?: Record<string, unknown>;
}

export interface ProjectTree {
  path: string;
  name: string;
}

const PLACEHOLDER = /\{\{\s*([a-z_.]+|(?:provides|uses)\.[a-z0-9@/._-]+)\s*\}\}/g;

function lookup(options: Record<string, unknown>, dotted: string): string | undefined {
  let cur: unknown = options;
  for (const part of dotted.split(".")) {
    if (typeof cur !== "object" || cur === null || Array.isArray(cur) || !(part in cur)) return undefined;
    cur = (cur as Record<string, unknown>)[part];
  }
  if (typeof cur === "string") return cur;
  return typeof cur === "boolean" || typeof cur === "number" ? String(cur) : undefined;
}

/** `text` with each {{options.NAME}} filled; any other placeholder, or an option with no value, throws. */
export function fillOptions(text: string, options: Record<string, unknown> = {}): string {
  return text.replace(PLACEHOLDER, (match, name: string) => {
    if (!name.startsWith("options.")) throw new Error(`{{${name}}}: only {{options.NAME}} fills it`);
    const value = lookup(options, name.slice("options.".length));
    if (value === undefined) throw new Error(`{{${match.slice(2, -2).trim()}}} has no value`);
    return value;
  });
}

/** The entries of the project folders' map. */
export function folderNames(name: string, projects: readonly ProjectTree[]): [string, string][] {
  return projects.map((project) => [project.path, name.replaceAll("{name}", project.name)]);
}
