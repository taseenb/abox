/**
 * The doctor's GitHub rows through repo-host@1 `checks`, by mode: a token's (`github credential` with its kind, `github
 * token expiry`, `github token scopes`, `same account`, `token reach`) and the App's (`github credential`, `github app
 * permissions|events|install`, `installation reach`). Both read the one probe (auth/probe.ts); the names, texts and
 * levels are the doctor's. Then, in both modes, one `github access OWNER/REPO` row per enabled repository (access.ts).
 */
import { HostError, isHostError } from "../../contracts/trigger@1/types.ts";
import type { AccessVerdict, HostCheck, RepoAccess } from "../../contracts/repo-host@1/types.ts";
import { DEFAULT_PREFIX, isObject, messageOf } from "../../lib/text.ts";
import type { GitHubApp, Installation } from "../auth/app.ts";
import { missingPermissions, permissionsFor } from "../auth/app-seal.ts";
import type { AppTokens } from "../auth/app-tokens.ts";
import { type AppProbe, NARROW_TOKEN, extraScopes, probeApp, readTokenProbe, tokenKind, unanswered } from "../auth/probe.ts";
import { HINTS } from "../auth/hints.ts";
import { parseExpiry } from "../auth/token.ts";
import { AppError, GitHubAuthError, authHint, bodyMessage, classify, hostAway, isSilence, noAnswer, retryAfterOf } from "../http/errors.ts";
import type { ApiAnswer } from "../api/types.ts";
import { NOT_CHECKED } from "./access.ts";
import {
  type ApiReads, Budget, type Checks, PAGES, type RateGovernor, appClient, byteOrder, canPush, fail, firstTen, heldToken, installationReads, objectOf, objects, ok,
  sameName, text, userRepos, warn,
} from "./reads.ts";

const ROTATE_TOKEN = HINTS.tokenRotate;

/** `github credential`, a row about the credential itself (repo-host@1 revision 2's `about`). */
const credentialRow = (level: typeof ok, text: string): HostCheck => ({ ...level("github credential", text), about: "credential" });

/** A `github access` row (revision 2's `about` and, for one repository, `repo`). */
const accessOf = (row: HostCheck, repo?: string): HostCheck => ({ ...row, about: "access", ...(repo !== undefined ? { repo } : {}) });

/** The `github token expiry` row (the doctor's `checkTokenExpiry`): none without an expiry header that reads. */
export function expiryRow(expires: string, nowMs: number): HostCheck | null {
  if (expires === "") return null;
  const at = parseExpiry(expires);
  if (at === null) return null;
  // whole days, as Go's integer division of Unix seconds (towards zero)
  const days = Math.trunc((Math.floor(at / 1000) - Math.floor(nowMs / 1000)) / 86_400) + 0;
  if (days > 7) return ok("github token expiry", `expires in ${days} days (${expires})`);
  const when = days < 0
    ? `the expiry date (${expires}) has passed`
    : days === 0
      ? `expires in less than a day (${expires})`
      : `expires in ${days} day(s) (${expires})`;
  return warn("github token expiry", `${when}. ${ROTATE_TOKEN}`);
}


/** `github credential`, `github token expiry`, `same account` (with repositories) and `token reach`, as the doctor said them. */
export function tokenChecks(gh: ApiReads, now: () => number = Date.now): Checks {
  return async (repos, managed, budget) => {
    let user: ApiAnswer | null;
    try {
      user = await gh.apiAnswer(null, "user", budget.left());
    } catch (error) {
      if (!(error instanceof GitHubAuthError)) throw error;
      user = null;
    }
    // the one token probe (auth/probe.ts): a fine-grained token, which names no scopes, is accepted
    const who = user === null ? null : readTokenProbe(user);
    // 4.6's words: a token GitHub rejects (401), or one it accepts without the repo scope
    if (who === null || who.status === 401) return [credentialRow(fail, HINTS.tokenRejected)];
    if (!who.ok && who.login !== "") return [credentialRow(fail, HINTS.tokenNoScope)];
    // GitHub did not answer, or rate-limited the token: nothing said about the token
    if (!who.ok && who.rateLimited === true) throw new HostError("rate", unanswered(who), { retry_after: retryAfterOf(user?.headers ?? new Headers()) });
    const status = who.status ?? 0;
    if (!who.ok && !isSilence(status) && status !== 200) {
      return [credentialRow(fail, `GitHub refused the token: ${bodyMessage(user?.text ?? "") || `HTTP ${status}`}`)];
    }
    if (!who.ok) throw noAnswer(unanswered(who));
    const rows: HostCheck[] = [credentialRow(ok, `sealed; ${tokenKind(who.scopes)} token accepted (login ${who.login})`)];
    const expiry = expiryRow(who.expires, now());
    if (expiry) rows.push(expiry);
    const extra = extraScopes(who.scopes);
    if (extra.length > 0) rows.push(warn("github token scopes", `the classic token has scopes abox does not need: ${extra.join(", ")}. ${NARROW_TOKEN}`));
    if (repos.length > 0) {
      const same: string[] = [];
      for (const slug of repos) {
        const owner = await gh.apiAnswer(slug, `repos/${slug}`, budget.left()).catch((error: unknown) => {
          if (error instanceof GitHubAuthError) return null;
          throw error;
        });
        const account = owner?.ok ? objectOf(owner).owner : null;
        const login = isObject(account) ? text(account.login) : "";
        if (login !== "" && sameName(login, who.login)) same.push(slug);
      }
      rows.push(same.length === 0
        ? ok("same account", "the token's account owns no configured repository")
        : warn("same account", `the token's account owns ${same.join(" ")}. Its own comments are ignored, so ${DEFAULT_PREFIX} typed as that ` +
          `account does nothing. ${HINTS.ownIdentity}`));
    }
    rows.push(await tokenReach(gh, managed, budget));
    return rows;
  };
}

/** The doctor's `token reach`: the repositories the token can push to that are not configured. */
async function tokenReach(gh: ApiReads, managed: string[], budget: Budget): Promise<HostCheck> {
  const extra: string[] = [];
  let truncated = true;
  let unavailable = false;
  for (let page = 1; page <= PAGES; page += 1) {
    const answer = await gh.apiAnswer(null, userRepos(page), budget.left()).catch((error: unknown) => {
      if (error instanceof GitHubAuthError) return null;
      throw error;
    });
    if (!answer?.ok) {
      unavailable = true;
      truncated = false;
      break;
    }
    const listed = objects(answer);
    for (const repo of listed) {
      const slug = text(repo.full_name);
      if (slug !== "" && canPush(repo) && !managed.some((m) => sameName(m, slug))) extra.push(slug);
    }
    if (listed.length < 100) {
      truncated = false;
      break;
    }
  }
  if (unavailable && extra.length === 0) {
    return warn("token reach", "could not list the repositories the token can reach because GitHub refused or failed the listing. Nothing was checked");
  }
  if (extra.length === 0) {
    return ok("token reach", `the token can push only to configured repositories${truncated ? " (the first 500 repositories were checked)" : ""}`);
  }
  return warn("token reach", `the token can push to ${extra.length} repositories abox does not manage: ${firstTen(extra)}. A classic ` +
    "repo-scope token reaches every repository its account can write to. Use a dedicated bot account that is a collaborator only on " +
    `the repositories in the config. See https://abox.my/docs/installation/github-app-or-token/`);
}

/** The row of an App's probe that GitHub refused: the key's (the clock's hint when GitHub names it), else `other`'s. */
const refusedRow = (error: AppError, other: (said: string) => HostCheck): HostCheck =>
  error.kind === "key-rejected" ? credentialRow(fail, authHint(error.detail) ?? HINTS.appKeyRejected) : other(error.detail || error.kind);

/** A repository's state in the App's eyes (the doctor's), and the problem's words for each that is one. */
type AppRepoState = "installed" | "not-installed" | "suspended" | "moved" | "permissions-not-accepted";
const PROBLEM: Readonly<Record<string, (slug: string) => string>> = {
  "not-installed": (slug) => `${slug} not installed`,
  suspended: (slug) => `${slug}: the installation is suspended`,
  moved: (slug) => `${slug} was renamed or transferred`,
};

/** The install page for a repository the App is not on: the installation serving another of its owner's, else the App's. */
function installLink(slug: string, served: Map<string, { id: number; type: string }>, appSlug: string): string {
  const owner = slug.slice(0, Math.max(slug.indexOf("/"), 0));
  for (const repo of [...served.keys()].sort(byteOrder)) {
    const other = repo.slice(0, Math.max(repo.indexOf("/"), 0));
    if (!sameName(other, owner)) continue;
    const installation = served.get(repo) as { id: number; type: string };
    return installation.type === "Organization"
      ? `https://github.com/organizations/${other}/settings/installations/${installation.id}`
      : `https://github.com/settings/installations/${installation.id}`;
  }
  return `https://github.com/apps/${appSlug}/installations/new`;
}

/** The doctor's App rows (`github credential`, `github app permissions|events|install`, `installation reach`). */
export function appChecks(tokens: AppTokens, governor?: RateGovernor): Checks {
  return async (repos, managed, budget) => {
    const key = tokens.app;
    if (key instanceof AppError) return [credentialRow(fail, HINTS.appKeyUnread)];
    const app = appClient(tokens);
    budget.left();
    let probe: AppProbe;
    try {
      probe = await probeApp(app);
    } catch (error) {
      if (!(error instanceof AppError)) throw error;
      const away = hostAway(error);
      if (away !== null) throw away;
      return [refusedRow(error, (said) => credentialRow(fail, `GitHub refused the App: ${said}`))];
    }
    const { app: found, missing, extra } = probe;
    const rows: HostCheck[] = [credentialRow(ok, `sealed; App key accepted (app ${found.slug}, acting as ${found.slug}[bot])`)];
    if (missing.length > 0) rows.push(fail("github app permissions", `the App lacks ${missing.join(", ")}. Add the missing permissions in the App's settings on GitHub, under Permissions`));
    else if (extra.length > 0) rows.push(warn("github app permissions", `the App has more permissions than abox needs: ${extra.join(", ")}. Remove the extra ones in the App's settings`));
    else rows.push(ok("github app permissions", "what abox needs, nothing more"));
    if (found.events.length > 0) {
      rows.push(warn("github app events", `the App subscribes to ${found.events.length} event(s), but abox needs none. Turn its webhook off in the App's settings`));
    }
    // the probe stopped before the repositories
    if (missing.length > 0) return rows;

    const states = new Map<string, AppRepoState>();
    const problems: string[] = [];
    const served = new Map<string, { id: number; type: string }>();
    for (const slug of repos) {
      budget.left();
      try {
        await repoState(tokens, app, slug, states, problems, served, governor);
      } catch (error) {
        if (!(error instanceof AppError)) throw error;
        // GitHub answered for the App already: its silence now is about this read alone
        const away = hostAway(error);
        const row = away !== null ? warn("github app install", `not checked: ${away.hint ?? away.message}`)
          : refusedRow(error, (said) => fail("github app install", `GitHub refused the App on ${slug}: ${said}`));
        return row.about === "credential" ? [row] : [...rows, row];
      }
    }
    const installed = repos.filter((slug) => states.get(slug) === "installed").length;
    const notInstalled = repos.filter((slug) => states.get(slug) === "not-installed");
    const others = repos.filter((slug) => {
      const state = states.get(slug);
      return state !== undefined && state !== "installed" && state !== "not-installed";
    });
    if (installed > 0 && notInstalled.length > 0 && others.length === 0) {
      // repositories of different owners are added on different pages
      const links = new Map<string, string[]>();
      for (const slug of notInstalled) {
        const link = installLink(slug, served, found.slug);
        links.set(link, [...(links.get(link) ?? []), slug]);
      }
      const parts = [...links].map(([link, them]) => `${them.join(", ")} (add ${them.length > 1 ? "them" : "it"} to the App's installation: ${link})`);
      rows.push(warn("github app install", `on ${installed} of ${repos.length} enabled repositories; not watched: ${parts.join("; ")}`));
    } else if (problems.length > 0) {
      rows.push(fail("github app install", `${problems.join("; ")}. Install or fix it at https://github.com/apps/${found.slug}/installations/new`));
    } else if (repos.length > 0) {
      rows.push(ok("github app install", `on every enabled repository (${repos.length})`));
    }

    const reach = await appReach(tokens, app, managed, budget);
    if (reach.unmanaged.length > 0) {
      rows.push(warn("installation reach", `the App can also see ${reach.unmanaged.join(" ")}${reach.truncated ? " (and more)" : ""}: least ` +
        "privilege says to install it on the configured repositories only"));
    } else if (!reach.unavailable) {
      rows.push(ok("installation reach", "only the configured repositories"));
    }
    return rows;
  };
}

/** One enabled repository: its installation, the accepted permissions, a read token, the repository; other failures stop. */
async function repoState(tokens: AppTokens, app: GitHubApp, slug: string, states: Map<string, AppRepoState>, problems: string[],
  served: Map<string, { id: number; type: string }>, governor?: RateGovernor): Promise<void> {
  const note = (kind: "not-installed" | "suspended" | "moved"): void => {
    states.set(slug, kind);
    problems.push(PROBLEM[kind]?.(slug) ?? slug);
  };
  const kindOf = (error: unknown): string => (error instanceof AppError ? error.kind : "");
  let installation: Installation;
  try {
    installation = await app.installation(slug);
  } catch (error) {
    const kind = kindOf(error);
    if (kind === "not-installed" || kind === "suspended" || kind === "moved") return note(kind);
    throw error;
  }
  const missing = missingPermissions(installation.permissions);
  if (missing.length > 0) {
    states.set(slug, "permissions-not-accepted");
    for (const name of missing) problems.push(`${slug}: the installation has not accepted ${name}`);
    return;
  }
  let token: string;
  try {
    token = heldToken(tokens, await app.mint(installation.id, slug, permissionsFor("read", installation.permissions)));
  } catch (error) {
    if (kindOf(error) === "not-installed") return note("not-installed");
    throw error;
  }
  // the repository through the client with that token: a 404 (the token does not cover it) or a move is the App's answer
  const answer = await installationReads(app, token, installation.id, governor).apiAnswer(slug, `repos/${slug}`);
  if (!answer.ok) {
    const kind = classify(answer.status, answer.text, "not-installed", answer.headers);
    if (kind.kind === "not-installed" || kind.kind === "moved") return note(kind.kind);
    throw answer.status === 0 ? new AppError("unavailable", answer.detail) : kind;
  }
  if (installation.id > 0 && (installation.type === "User" || installation.type === "Organization")) {
    served.set(slug, { id: installation.id, type: installation.type });
  }
  tokens.served(slug);
  states.set(slug, "installed");
}

/** The repositories the App's installations can see that are not configured. */
async function appReach(tokens: AppTokens, app: GitHubApp, managed: string[], budget: Budget): Promise<{ unmanaged: string[]; truncated: boolean; unavailable: boolean }> {
  const unmanaged: string[] = [];
  let truncated = false;
  try {
    budget.left();
    const list = await app.installationList();
    truncated = list.truncated;
    for (const installation of list.installations) {
      budget.left();
      const listed = await app.installationRepos(heldToken(tokens, await app.mintAll(installation.id, { metadata: "read" })));
      truncated ||= listed.truncated;
      for (const repo of listed.repos) if (!managed.some((m) => sameName(m, repo.full_name))) unmanaged.push(repo.full_name);
    }
  } catch (error) {
    if (isHostError(error)) throw error;
    return { unmanaged, truncated: false, unavailable: true };
  }
  return { unmanaged, truncated, unavailable: false };
}

/** Past this little time left, no access read starts (the doctor's answer must beat `checks`' own bound). */
const ACCESS_MARGIN_MS = 1_000;

/** `work`'s answer, or null when `ms` pass first (its later failure is dropped). */
async function within<T>(work: Promise<T>, ms: number): Promise<{ answer: T } | { error: unknown } | null> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<null>((resolve) => {
    timer = setTimeout(() => resolve(null), ms);
  });
  try {
    return await Promise.race([work.then((answer) => ({ answer }), (error: unknown) => ({ error })), late]);
  } finally {
    clearTimeout(timer);
  }
}

const sentence = (verdict: AccessVerdict): string => (verdict.why ?? "").replace(/\.$/, "");

/** One repository's row: ok when the box can push and open pull requests, else what it cannot and the fix. */
function accessRow(slug: string, access: RepoAccess): HostCheck {
  const name = `github access ${slug}`;
  const change = access.change ?? { ok: true, why: NOT_CHECKED };
  const as = access.login === "" ? "" : ` as ${access.login}`;
  if (access.push.ok && change.ok) {
    return accessOf(ok(name, change.why === NOT_CHECKED ? `can push${as}; whether it can open pull requests was not checked` : `can push and open pull requests${as}`), slug);
  }
  const what = !access.push.ok && !change.ok ? "cannot push or open pull requests" : access.push.ok ? "can push, but cannot open pull requests" : "cannot push";
  const fixes = [...new Set([access.push, change].filter((verdict) => !verdict.ok).map(sentence).filter((why) => why !== ""))];
  return accessOf(fail(name, [what, ...fixes].join(". ")), slug);
}

/**
 * The doctor's `github access OWNER/REPO` rows, both modes: push and pull requests per enabled repository
 * through `read` (access.ts), within the budget; past it, one row says how many were not checked.
 */
export async function accessRows(read: (slug: string) => Promise<RepoAccess>, repos: string[], budget: Budget): Promise<HostCheck[]> {
  const rows: HostCheck[] = [];
  for (const [index, slug] of repos.entries()) {
    const left = budget.remaining() - ACCESS_MARGIN_MS;
    const got = left > 0 ? await within(read(slug), left) : null;
    if (got === null) {
      const rest = repos.length - index;
      rows.push(accessOf(warn("github access", `${rest} of ${repos.length} enabled repositories not checked: the doctor's time ran out. Run sudo abox doctor again to check them`)));
      break;
    }
    rows.push("answer" in got ? accessRow(slug, got.answer) : accessOf(warn(`github access ${slug}`, `not checked: ${messageOf(got.error)}`), slug));
  }
  return rows;
}
