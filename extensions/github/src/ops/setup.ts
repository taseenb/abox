/**
 * The github extension's setup reads (extension.json `setup`, its show steps), listed in ops.ts: each answers a
 * SetupShow (lines, a link, a wait) that abox's CLI prints as given. app_help: where GitHub shows an App's ID and
 * key, and the permissions abox needs (permissions.json); app_reach: where the sealed App is installed (app_status), and
 * its install link while it reaches no repository; token_help: GitHub's two token pages. whoami is the setup's person
 * (the person who sets the box up, for abox to add to the people list), not a SetupShow.
 *
 * The three are function declarations: ops.ts lists them and this file reads ops.ts's helpers, and a declared function
 * is there before either module runs (as create-app.ts).
 */
import type { OpRequest, SetupShow } from "abox:ext";

import { GitHubApp } from "../auth/app.ts";
import { OPTIONAL_PERMISSIONS, REQUIRED_PERMISSIONS, parseAppCredential } from "../auth/app-seal.ts";
import { HINTS } from "../auth/hints.ts";
import { APP_KEY, GITHUB_WEB, appStatus, modeOf, refused, str, type Answer, type OpContext } from "./ops.ts";

/** GitHub's page for a fine-grained token (it takes no fields): a literal, since ops.ts's GITHUB_WEB is read only once
 * both modules have run. */
export const FINE_TOKEN_PAGE = "https://github.com/settings/personal-access-tokens/new";
/** The wait after the App's install link. */
export const INSTALLED_WAIT = "Press Enter once it is installed";

const shown = (show: SetupShow): Answer => ({ result: show as unknown as Record<string, unknown> });

/** `name level, …` sorted by name, as GitHub's form lists them. */
function levels(permissions: Readonly<Record<string, string>>): string {
  return Object.keys(permissions).sort().map((name) => `${name} ${permissions[name] ?? ""}`).join(", ");
}

/** The permissions abox needs of an App, and the one it may have (permissions.json). */
function permissionsLine(): string {
  const optional = Object.keys(OPTIONAL_PERMISSIONS).length > 0 ? ` (optional: ${levels(OPTIONAL_PERMISSIONS)})` : "";
  return `Repository permissions: ${levels(REQUIRED_PERMISSIONS)}${optional}`;
}

/** github.app_help: where GitHub shows what set_app asks (the App ID, the key), and what the App needs. */
export async function appHelp(_request: OpRequest, _context: OpContext): Promise<Answer> {
  return shown({
    lines: [
      "A GitHub App you already have. From GitHub:",
      "  App ID        GitHub > Settings > Developer settings > GitHub Apps > the App > General (\"App ID\");",
      "                an organisation's App: its Settings > Developer settings > GitHub Apps",
      "  private key   the same page, \"Private keys\" > Generate a private key (a .pem file is downloaded)",
      "  installed     the App's \"Install App\" tab, on the repositories abox works on",
      `  permissions   ${permissionsLine()}`,
    ],
    link: { label: "Your GitHub Apps", url: `${GITHUB_WEB}/settings/apps` },
  });
}

/** The first n of names, and how many more. */
function some(names: string[], n: number): string {
  return names.length <= n ? names.join(", ") : `${names.slice(0, n).join(", ")} and ${names.length - n} more`;
}

interface Installation {
  account?: unknown;
  missing?: unknown;
  repos?: unknown;
  truncated?: unknown;
}

const strings = (value: unknown): string[] => (Array.isArray(value) ? value.map(str).filter((s) => s !== "") : []);

/**
 * github.app_reach: app_status in words: the accounts the App is installed on, an account that has not accepted its
 * permissions, how many repositories it reaches; while it reaches none, its install link and a wait. The op is not told
 * the box's repositories: the setup's last read (repos.host) shows each one's access. GitHub's silence is a line, not a
 * refusal, so the setup goes on to that read once the key is sealed.
 */
export async function appReach(request: OpRequest, context: OpContext): Promise<Answer> {
  if (context.credential(APP_KEY) === null) return refused(`no App key is sealed. ${HINTS.noAppKey}`);
  const status = (await appStatus(request, context)).result;
  if (typeof status.error === "string") {
    return shown({ lines: [`Could not read what the App reaches: ${status.error}.`, HINTS.view] });
  }
  const installations = (Array.isArray(status.installations) ? status.installations : []) as Installation[];
  const url = str(status.install_url);
  const lines: string[] = [];
  const accounts = installations.map((i) => str(i.account)).filter((a) => a !== "");
  if (accounts.length > 0) lines.push(`The App ${str(status.slug)} is installed on ${accounts.join(", ")}.`);
  const repos: string[] = [];
  let truncated = status.truncated === true;
  for (const i of installations) {
    repos.push(...strings(i.repos));
    truncated ||= i.truncated === true;
    const missing = strings(i.missing);
    if (missing.length > 0) {
      lines.push(`${str(i.account)} has not accepted the App's permissions: ${missing.join(", ")} (its installation's page on GitHub).`);
    }
  }
  if (repos.length > 0) {
    const more = truncated ? " (GitHub listed the first ones only)" : "";
    lines.push(`The App reaches ${repos.length} ${repos.length === 1 ? "repository" : "repositories"}${more}: ${some(repos, 3)}.`);
    return shown({ lines });
  }
  lines.push(installations.length === 0 ? "The App is installed nowhere yet: install it on your repositories."
    : "The App reaches no repository: choose them on its installation's page on GitHub.");
  if (url === "") return shown({ lines });
  return shown({ lines, link: { label: "Install the App on the repositories the agents work on", url }, wait: INSTALLED_WAIT });
}

/**
 * github.token_help: GitHub's two token pages; the classic one's note is abox-HOST (the box's host name, as app_begin's
 * App name: an op is not told the name a client calls the box by).
 */
export async function tokenHelp(_request: OpRequest, context: OpContext): Promise<Answer> {
  const classic = `${GITHUB_WEB}/settings/tokens/new?scopes=repo&description=${encodeURIComponent(`abox-${context.host || "box"}`)}`;
  return shown({
    lines: [
      "Make a token on GitHub, then paste it here. Either kind works:",
      `  classic       ${classic}`,
      `  fine-grained  ${FINE_TOKEN_PAGE}`,
      "A fine-grained token needs Contents, Issues and Pull requests (read and write) and Metadata (read), on the repositories.",
      "abox ignores the comments of the token's own account. When the setup asks for your login, give the account you comment",
      "from, not the token's.",
    ],
  });
}

/**
 * github.whoami: the person who sets the box up, `{source: "github", id: LOGIN}`, for abox to add them to the people
 * list. In App mode it is the App's owner when the owner is a person, and `{}` when it is an organisation. In token mode
 * it is `{}`: the box ignores the comments of the token's own account (events/mention.ts), so that account on the list
 * could never use /abox. A failure answers `{}` too, never a refusal: abox then asks for the login.
 */
export async function whoami(request: OpRequest, context: OpContext): Promise<Answer> {
  const person = (login: string): Answer => ({ result: login === "" ? {} : { source: "github", id: login } });
  try {
    if (modeOf(request) === "token") return person("");
    const key = context.credential(APP_KEY);
    if (key === null) return person("");
    const { owner } = await new GitHubApp({ credential: parseAppCredential(key), api: context.api }).app();
    return person(owner.type === "User" ? owner.account : "");
  } catch {
    return person("");
  }
}
