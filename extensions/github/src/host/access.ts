/**
 * repo-host@1's `access`: whether the box can push to a repository and open a pull request there, who its
 * credential acts as, and the credential's kind and name (revision 2: `APP_CREDENTIAL`, `TOKEN_CREDENTIAL`). Push is git's own question, `GET https://github.com/S.git/info/refs
 * ?service=git-receive-pack` with the credential as basic auth (`x-access-token`), its status read (200 push; 401 or
 * 403 no push; 404 no access; anything else `transient`), its body never read past a small cap. The App asks it with a
 * `git` token minted for the read after the installation lookup; a token asks it with itself. Pull requests: the App
 * installation's `pull_requests: write`; a classic token's `repo` scope and push; a fine-grained token's empty
 * `POST /repos/S/pulls` (a 403 "Resource not accessible" is no, a 422 yes, anything else "not checked"). Each
 * yes is kept a minute per repository and question; a refusal is asked again. A token is never in a URL, a log line
 * or a `why`. `paths` (revision 3): only a change under `.github/workflows/` needs more than push, the App
 * installation's `workflows: write` or a classic token's `workflow` scope; a fine-grained token's is "not checked".
 */
import { HostError } from "../../contracts/trigger@1/types.ts";
import type { AccessKind, AccessVerdict, RepoAccess } from "../../contracts/repo-host@1/types.ts";
import type { TokenSource } from "../api/types.ts";
import { type Installation, GitHubApp } from "../auth/app.ts";
import { level, permissionsFor } from "../auth/app-seal.ts";
import { AppTokens } from "../auth/app-tokens.ts";
import { readTokenProbe, tokenKind } from "../auth/probe.ts";
import { AppError, REPO_KINDS, appFailure, bodyMessage, readFailure } from "../http/errors.ts";
import { DEFAULT_API, type Fetch, rest } from "../http/rest.ts";
import { type ApiReads, appClient, heldToken } from "./reads.ts";

/** The credential as a sentence's subject (repo-host@1 revision 2's `credential`): the core's refusals start with it. */
const APP_CREDENTIAL = "The box's GitHub App";
const TOKEN_CREDENTIAL = "The box's token";

/** How long a yes is kept, per repository and question. */
export const ACCESS_CACHE_MS = 60_000;
/**
 * How long any other answer is kept: a loop of refused reads (the gateway's route) mints no App token
 * each time, and an App installed since shows at the next push a few seconds later.
 */
export const ACCESS_REFUSED_MS = 12_000;
/** The push check's body is never read past this. */
const ACCESS_PROBE_MAX_BYTES = 16 * 1024;
const ACCESS_TIMEOUT_MS = 30_000;
/** What `change` answers when GitHub's answer does not tell: no run is refused on a guess. */
export const NOT_CHECKED = "not checked";

/** The files GitHub takes from a push only with a permission of their own. */
const WORKFLOWS = ".github/workflows/";

const yes: AccessVerdict = { ok: true };
const no = (why: string): AccessVerdict => ({ ok: false, why });

/** Where git reaches GitHub: github.com for GitHub's API, a test's fake GitHub at its own origin. */
export function gitWebOf(api: string): string {
  const base = api.replace(/\/+$/, "");
  return base === DEFAULT_API ? "https://github.com" : base;
}

interface AccessOptions {
  /** The host's credential: the App's tokens, or a token's source. */
  tokens: TokenSource;
  /** The token's GETs (`GET /user`, its probe); the App's are its own. */
  gh: ApiReads;
  /** GitHub's API for a token's calls (the App's is its client's). */
  api?: string;
  fetch?: Fetch;
  /** Who it acts as (`health`'s login, which knows it once). */
  login: () => Promise<string>;
  now?: () => number;
}

/** The access read with its cache. */
export class Access {
  private readonly options: AccessOptions;
  private readonly now: () => number;
  private readonly cache = new Map<string, { answer: RepoAccess; until: number }>();

  constructor(options: AccessOptions) {
    this.options = options;
    this.now = options.now ?? Date.now;
  }

  /**
   * The answer for `slug` (a valid GitHub slug), `change` and `paths` read only when asked. No path under
   * `WORKFLOWS`, or no push: `paths` is `push`'s verdict.
   */
  async read(slug: string, change: boolean, paths: readonly string[] = []): Promise<RepoAccess> {
    const answer = await this.kept(slug, change, paths.some((path) => path.startsWith(WORKFLOWS)));
    return paths.length === 0 ? answer : { ...answer, paths: answer.paths ?? { ...answer.push } };
  }

  /**
   * A yes kept under a minute, any other answer under `ACCESS_REFUSED_MS`, is answered as it is. The key holds whether
   * workflows were asked about, never the paths; `paths` is in the answer only when they were and the box can push.
   */
  private async kept(slug: string, change: boolean, workflows: boolean): Promise<RepoAccess> {
    const key = `${slug.toLowerCase()}\n${change ? "change" : "push"}${workflows ? "\nworkflows" : ""}`;
    const kept = this.cache.get(key);
    if (kept && kept.until > this.now()) return structuredClone(kept.answer);
    const tokens = this.options.tokens;
    const answer = tokens instanceof AppTokens ? await this.app(tokens, slug, change, workflows) : await this.token(slug, change, workflows);
    // a refusal is kept only briefly: an App installed since, a permission granted, shows within seconds
    const keptFor = [answer.push, answer.change, answer.paths].every((verdict) => verdict === undefined || verdict.ok) ? ACCESS_CACHE_MS : ACCESS_REFUSED_MS;
    this.cache.set(key, { answer, until: this.now() + keptFor });
    return structuredClone(answer);
  }

  /** The push check's status with `token` (no answer at all is `transient`). */
  private async receivePack(api: string, slug: string, token: string): Promise<number> {
    const fetch = this.options.fetch;
    const answer = await rest(
      { url: `${gitWebOf(api)}/${slug}.git/info/refs?service=git-receive-pack`, basic: { username: "x-access-token", password: token }, accept: "*/*", timeoutMs: ACCESS_TIMEOUT_MS },
      { maxBytes: ACCESS_PROBE_MAX_BYTES, ...(fetch !== undefined ? { fetch } : {}) },
    );
    if (!answer.answered) throw new HostError("transient", `GitHub did not answer the push check of ${slug} (${answer.why})`);
    if ([200, 401, 403, 404].includes(answer.status)) return answer.status;
    throw new HostError("transient", `GitHub answered HTTP ${answer.status} to the push check of ${slug}`);
  }

  /** The App: the installation lookup, then (with `contents: write`) a `git` token minted for the check alone. */
  private async app(tokens: AppTokens, slug: string, change: boolean, workflows: boolean): Promise<RepoAccess> {
    const app = appClient(tokens);
    const login = await this.options.login();
    let appSlug = tokens.slug;
    let installation: Installation;
    try {
      appSlug ??= (await tokens.whoami()).slug;
      installation = await app.installation(slug);
    } catch (error) {
      if (!(error instanceof AppError) || !REPO_KINDS.includes(error.kind)) throw appFailure(error, slug, appSlug);
      const why = appProblem(error.kind, slug, appSlug);
      return { push: no(why), ...(change ? { change: no(why) } : {}), login, kind: "app", credential: APP_CREDENTIAL };
    }
    const push = level(installation.permissions.contents) >= level("write")
      ? await this.appPush(app, tokens, installation, slug, appSlug)
      : no(`Accept the GitHub App's Contents write permission in its installation settings for ${slug}.`);
    const pulls = level(installation.permissions.pull_requests) >= level("write")
      ? yes
      : no(`Accept the GitHub App's Pull requests write permission in its installation settings for ${slug}.`);
    // a push token minted before the permission was accepted lacks it for up to an hour: the next push mints its own
    if (workflows) tokens.forget(slug, "git");
    const files = level(installation.permissions.workflows) >= level("write")
      ? yes
      : no(`The GitHub App has no permission for workflows, so GitHub refuses a push that changes \`${WORKFLOWS}\`. ` +
        `Give it the Workflows write permission in the App's settings, then accept it in its installation settings for ${slug}.`);
    return { push, ...(change ? { change: pulls } : {}), ...(workflows && push.ok ? { paths: files } : {}), login, kind: "app", credential: APP_CREDENTIAL };
  }

  private async appPush(app: GitHubApp, tokens: AppTokens, installation: Installation, slug: string, appSlug: string | null): Promise<AccessVerdict> {
    let token: string;
    try {
      token = heldToken(tokens, await app.mint(installation.id, slug, permissionsFor("git", installation.permissions)));
    } catch (error) {
      if (!(error instanceof AppError) || !REPO_KINDS.includes(error.kind)) throw appFailure(error, slug, appSlug);
      return no(appProblem(error.kind, slug, appSlug));
    }
    // the App serves the repository: agentd's next ask goes to GitHub at once
    tokens.served(slug);
    const status = await this.receivePack(app.api, slug, token);
    if (status === 200) return yes;
    return no(status === 404 ? appProblem("not-installed", slug, appSlug) : `Give the GitHub App write access to ${slug} in its installation settings.`);
  }

  /** A token: its probe (`GET /user`: login and kind), the push check with itself, then its pull requests when asked. */
  private async token(slug: string, change: boolean, workflows: boolean): Promise<RepoAccess> {
    const { gh, tokens } = this.options;
    const user = await gh.apiAnswer(null, "user");
    if (!user.ok) throw readFailure("user", user);
    const probe = readTokenProbe(user);
    if (probe.login === "") throw new HostError("transient", `GitHub's answer to GET /user does not read: ${probe.error}`);
    const kind: AccessKind = tokenKind(probe.scopes);
    const login = probe.login;
    const token = await tokens.token(slug, "git");
    const status = await this.receivePack(this.options.api ?? DEFAULT_API, slug, token);
    const push = status === 200 ? yes : no(tokenProblem(kind, status, slug, login));
    const files = workflows && push.ok ? { paths: tokenWorkflows(probe.scopes) } : {};
    if (!change) return { push, ...files, login, kind, credential: TOKEN_CREDENTIAL };
    let pulls: AccessVerdict;
    if (kind === "classic") pulls = !probe.ok ? no("Give the token the repo scope on GitHub, or seal a token that has it.") : push;
    else pulls = await this.fineGrainedPulls(slug, token);
    return { push, change: pulls, ...files, login, kind, credential: TOKEN_CREDENTIAL };
  }

  /** GitHub lists no fine-grained token's permissions, so an empty `POST /repos/S/pulls` asks (nothing is created). */
  private async fineGrainedPulls(slug: string, token: string): Promise<AccessVerdict> {
    const fetch = this.options.fetch;
    const answer = await rest(
      { url: `${(this.options.api ?? DEFAULT_API).replace(/\/+$/, "")}/repos/${slug}/pulls`, method: "POST", bearer: token, body: {}, timeoutMs: ACCESS_TIMEOUT_MS },
      { maxBytes: ACCESS_PROBE_MAX_BYTES, ...(fetch !== undefined ? { fetch } : {}) },
    );
    if (!answer.answered) return { ok: true, why: NOT_CHECKED };
    if (answer.status === 422) return yes;
    if (answer.status === 403 && /resource not accessible/i.test(bodyMessage(answer.text ?? ""))) {
      const named = (answer.headers.get("x-accepted-github-permissions") ?? "").trim();
      const wanted = /^[a-z_=,; ]{1,100}$/.test(named) ? named : "pull_requests=write";
      return no(`Grant the fine-grained token the permission ${wanted} on ${slug} on GitHub.`);
    }
    return { ok: true, why: NOT_CHECKED };
  }
}

/** The App's problem with a repository as one sentence that names the fix (its install link once its slug is known). */
function appProblem(kind: string, slug: string, appSlug: string | null): string {
  switch (kind) {
    case "not-installed":
      return appSlug ? `Install the GitHub App on ${slug} at https://github.com/apps/${appSlug}/installations/new.` : `Install the GitHub App on ${slug}.`;
    case "suspended":
      return `Unsuspend the GitHub App's installation for ${slug} in its settings on GitHub.`;
    case "permission-denied":
      return `Accept the GitHub App's new permissions in its installation settings for ${slug}.`;
    case "moved":
      return `Update the box's configuration, because ${slug} was renamed or transferred.`;
    default:
      return `Check the GitHub App's installation for ${slug} on GitHub.`;
  }
}

/** A token's word on workflows: a classic one's scopes tell, a fine-grained one's permissions GitHub lists nowhere. */
function tokenWorkflows(scopes: string[] | null): AccessVerdict {
  if (scopes === null) return { ok: true, why: NOT_CHECKED };
  if (scopes.includes("workflow")) return yes;
  return no(`The token has no workflow scope, so GitHub refuses a push that changes \`${WORKFLOWS}\`. ` +
    "Give the token the workflow scope on GitHub, or seal a token that has it.");
}

/** A token's refused push check as one sentence that names the fix. */
function tokenProblem(kind: AccessKind, status: number, slug: string, login: string): string {
  if (kind === "fine-grained") {
    return status === 404
      ? `Add ${slug} to the fine-grained token's repositories on GitHub, with Contents write access.`
      : `Grant the fine-grained token Contents write access on ${slug} on GitHub.`;
  }
  return status === 404 ? `Check that ${slug} exists, and give ${login} write access to it on GitHub.` : `Give ${login} write access to ${slug} on GitHub.`;
}
