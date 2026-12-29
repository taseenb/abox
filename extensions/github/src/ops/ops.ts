/**
 * The github extension's admin operations (extension.json `ops`, called through main.ts): the token and App key set,
 * tested and switched, and the App created from the browser (create-app.ts: a hand-off to GitHub's manifest form, then
 * its callback), and the setup's reads and its person (setup.ts).
 * abox hands each the request, its credentials at `$CREDENTIALS_DIRECTORY/NAME`, and reads one answer, which the root
 * helper checks against the manifest before it seals or sets anything (docs/extensions.md, "Admin operations").
 *
 * A refusal is `result.error`, exit 0 and nothing sealed or set: the web keeps no stderr. A test points
 * ABOX_GITHUB_API at a fake on this machine (loopback only).
 */
import type { Op as EntryOp, OpAnswer, OpCtx, OpRequest } from "abox:ext";
import { readFileSync } from "node:fs";
import { hostname } from "node:os";
import { join } from "node:path";

import { GitHubApp } from "../auth/app.ts";
import { AppError, CLOCK_HINT, authHint } from "../http/errors.ts";
import { DEFAULT_API } from "../http/rest.ts";
import { OPTIONAL_PERMISSIONS, REQUIRED_PERMISSIONS, missingPermissions, parseAppCredential } from "../auth/app-seal.ts";
import { HINTS } from "../auth/hints.ts";
import { NARROW_TOKEN, extraScopes, probeApp, probeToken, tokenKind } from "../auth/probe.ts";
import { messageOf } from "../../lib/text.ts";
import { parseExpiry } from "../auth/token.ts";
import { appBegin, appConvert } from "./create-app.ts";
import { appHelp, appReach, tokenHelp, whoami } from "./setup.ts";

export const TOKEN = "github_token";
export const APP_KEY = "github_app_key";
export const GITHUB_WEB = "https://github.com";
export const REQUEST_TIMEOUT_MS = 30_000;
const LOOPBACK = /^http:\/\/127\.0\.0\.1:[0-9]{1,5}$/;

/** An op's answer (abox:ext's OpAnswer), its result always an object: a refusal is result.error. */
export type Answer = OpAnswer & { result: Record<string, unknown> };

/** What is GitHub's of an op's context, built from ctx.env: GitHub's API, its sealed credentials (null: not sealed),
 * the host's name. */
export interface OpContext {
  api: string;
  credential(name: string): string | null;
  host: string;
}

type Op = (request: OpRequest, context: OpContext) => Promise<Answer>;

export const refused = (error: string): Answer => ({ result: { error } });
export const str = (value: unknown): string => (typeof value === "string" ? value : "");

/**
 * GitHub's API: ABOX_GITHUB_API when it names a fake on this machine, else GitHub's; in the test build (ABOX_TEST_BUILD=1:
 * abox's test binary and the runner's test isolation set it) an unset one is an error, never GitHub's.
 */
export function apiOf(env: OpCtx["env"]): string {
  const given = env.ABOX_GITHUB_API ?? "";
  if (given === "" && env.ABOX_TEST_BUILD === "1") throw new Error("the test build never calls GitHub: set ABOX_GITHUB_API");
  if (given === "") return DEFAULT_API;
  if (!LOOPBACK.test(given)) throw new Error("ABOX_GITHUB_API may only name a fake GitHub on this machine (http://127.0.0.1:PORT)");
  return given;
}

/** The op's credential NAME from systemd's credentials folder, null when it is not sealed (not there). */
function credentialsOf(env: OpCtx["env"]): (name: string) => string | null {
  return (name) => {
    const dir = env.CREDENTIALS_DIRECTORY ?? "";
    if (dir === "") return null;
    try {
      const text = readFileSync(join(dir, name), "utf8");
      return text === "" ? null : text;
    } catch {
      return null;
    }
  };
}

/**
 * The token's probe (auth/probe.ts) as the ops answer it: its login, its kind (`classic`, or `fine-grained`, which names
 * no scopes), its scopes, its expiry; a classic token's scopes abox does not need are a `warning`.
 */
async function tokenAnswer(api: string, token: string): Promise<Record<string, unknown>> {
  const probe = await probeToken(token, api);
  // `rejected`: GitHub refused the token itself (401); any other failure says nothing about it
  if (probe.login === "") return { ok: false, error: probe.error, ...(probe.status === 401 ? { rejected: true } : {}) };
  const at = probe.expires === "" ? null : parseExpiry(probe.expires);
  const answer: Record<string, unknown> = { ok: true, login: probe.login, kind: tokenKind(probe.scopes), scopes: probe.scopes,
    expires: at === null ? null : new Date(at).toISOString() };
  const extra = extraScopes(probe.scopes);
  if (extra.length > 0) answer.warning = `the classic token has scopes abox does not need: ${extra.join(", ")}. ${NARROW_TOKEN}`;
  return probe.ok ? answer : { ...answer, ok: false, error: probe.error };
}

/** GitHub refused the App key, or it does not read; a 401 that names the box's clock is not the key's. */
export const keyRejected = (error: unknown): { rejected?: true } =>
  error instanceof AppError && error.kind === "key-rejected" && authHint(error.detail) !== CLOCK_HINT ? { rejected: true } : {};

/** An App's failure in the ops' words: a wrong clock's is its hint, never the key's. */
export const appSaid = (error: unknown): string =>
  error instanceof AppError && error.kind === "key-rejected" && authHint(error.detail) === CLOCK_HINT ? CLOCK_HINT : messageOf(error);

/** The App key's probe (auth/probe.ts) as the ops answer it: the App, its permissions against abox's, its installations. */
async function appAnswer(api: string, credential: string): Promise<Record<string, unknown>> {
  let app: GitHubApp;
  try {
    app = new GitHubApp({ credential: parseAppCredential(credential), api });
  } catch (error) {
    return { ok: false, error: messageOf(error), rejected: true };
  }
  try {
    const { app: me, missing, installations } = await probeApp(app, { installations: true });
    const probe = {
      ok: missing.length === 0,
      app_id: me.id,
      slug: me.slug,
      name: me.name,
      login: `${me.slug}[bot]`,
      permissions: me.permissions,
      missing,
      installations: (installations ?? []).map((i) => ({ id: i.id, account: i.account, type: i.type })),
    };
    return missing.length === 0 ? probe : { ...probe, error: `the App lacks the permissions ${missing.join(", ")}` };
  } catch (error) {
    return { ok: false, app_id: app.appId, error: appSaid(error), ...keyRejected(error) };
  }
}

export const modeOf = (request: OpRequest): string => (request.options.auth === "token" ? "token" : "app");

export const status: Op = async (request, context) => {
  const token = context.credential(TOKEN);
  const key = context.credential(APP_KEY);
  const mode = modeOf(request);
  const result: Record<string, unknown> = { mode, sealed: { [TOKEN]: token !== null, [APP_KEY]: key !== null } };
  if (key !== null) result.app = await appAnswer(context.api, key);
  if (token !== null && mode === "token") result.token = await tokenAnswer(context.api, token);
  const acting = mode === "app" ? (result.app as { login?: string } | undefined) : (result.token as { login?: string } | undefined);
  result.login = acting?.login ?? null;
  // what an App needs (permissions.json), for a client's registration link (abox github setup has no tree to read it from)
  result.permissions = { required: REQUIRED_PERMISSIONS, optional: OPTIONAL_PERMISSIONS };
  return { result };
};


/**
 * github.test: the probe of the mode's credential (the `auth` option: `app` or `token`), or of `which` (`token` or
 * `app`) when given. The other one is `not used`, neither probed nor a failure; the one tested but not sealed is `not
 * connected`, a failure. `ok` (what `abox auth test` reads): every one tested is sealed and passed.
 */
export const testOp: Op = async (request, context) => {
  const which = str(request.args.which);
  const mode = modeOf(request);
  const result: Record<string, unknown> = {};
  const passed: boolean[] = [];
  for (const [name, kind, own] of [[TOKEN, "token", "token"], [APP_KEY, "app", "app"]] as const) {
    if (which !== "" && which !== kind) continue;
    if (which === "" && own !== mode) {
      result[kind] = { ok: true, status: "not used" };
      continue;
    }
    const value = context.credential(name);
    if (value === null) {
      result[kind] = { ok: false, sealed: false, status: "not connected", error: `not connected. ${HINTS.notConnected}` };
      passed.push(false);
      continue;
    }
    const probe = kind === "token" ? await tokenAnswer(context.api, value) : await appAnswer(context.api, value);
    result[kind] = probe;
    passed.push(probe.ok === true);
  }
  result.ok = passed.length > 0 && passed.every(Boolean);
  return { result };
};

/** github.set_token: the token, tested, sealed; the mode `token` when `use`. */
export const setToken: Op = async (request, context) => {
  const token = str(request.args.token).trim();
  if (token === "") return refused("the token is empty");
  const probe = await tokenAnswer(context.api, token);
  if (probe.ok !== true) return refused(`the token was not sealed: ${str(probe.error)}`);
  const answer: Answer = { result: { sealed: TOKEN, login: probe.login, mode: request.args.use === true ? "token" : modeOf(request) }, seal: { [TOKEN]: token } };
  if (request.args.use === true) answer.set = { auth: "token" };
  return answer;
};

/** github.set_app: an App's id and key, tested together, sealed as `app_id=N`, a line, the key; the mode `app`. */
export const setApp: Op = async (request, context) => {
  const credential = `app_id=${str(request.args.app_id)}\n${str(request.args.key).trim()}\n`;
  const probe = await appAnswer(context.api, credential);
  if (probe.ok !== true) return refused(`the App key was not sealed: ${str(probe.error)}`);
  return { result: { sealed: APP_KEY, app_id: probe.app_id, slug: probe.slug, login: probe.login, installations: probe.installations, mode: "app" },
    seal: { [APP_KEY]: credential }, set: { auth: "app" } };
};

/** github.use: the mode switched to a sealed credential that GitHub accepts (tested first, as set_token and set_app do). */
export const use: Op = async (request, context) => {
  const mode = str(request.args.mode) === "token" ? "token" : "app";
  const value = context.credential(mode === "token" ? TOKEN : APP_KEY);
  if (value === null) return refused(mode === "token" ? HINTS.useNoToken : HINTS.useNoAppKey);
  const probe = mode === "token" ? await tokenAnswer(context.api, value) : await appAnswer(context.api, value);
  if (probe.ok !== true) {
    // GitHub's own refusal (401) is the credential's; an accepted one lacks a scope or a permission; GitHub's silence neither
    const token = probe.login === undefined ? (probe.rejected === true ? HINTS.tokenRejected : "") : HINTS.tokenNoScope;
    // no app_id: the key does not read
    const app = probe.rejected === true ? (probe.app_id === undefined ? HINTS.appKeyUnread : HINTS.appKeyRejected) : "";
    const rejected = mode === "token" ? token : app;
    return refused(`the box was not switched to the ${mode === "token" ? "token" : "App"}: ${str(probe.error).replace(/\.$/, "")}.${rejected === "" ? "" : ` ${rejected}`}`);
  }
  return { result: { mode, login: probe.login }, set: { auth: mode } };
};

export const appStatus: Op = async (_request, context) => {
  const key = context.credential(APP_KEY);
  if (key === null) return refused("no App key is sealed");
  let app: GitHubApp;
  try {
    app = new GitHubApp({ credential: parseAppCredential(key), api: context.api });
  } catch (error) {
    return refused(messageOf(error));
  }
  try {
    const me = await app.app();
    const list = await app.installationList();
    const installations = [];
    for (const i of list.installations) {
      const minted = await app.mintAll(i.id, { metadata: "read" });
      const { repos, truncated } = await app.installationRepos(minted.token);
      installations.push({ id: i.id, account: i.account, type: i.type, missing: missingPermissions(i.permissions),
        repos: repos.map((r) => r.full_name), truncated });
    }
    return { result: { app_id: me.id, slug: me.slug, install_url: `${GITHUB_WEB}/apps/${me.slug}/installations/new`, installations, truncated: list.truncated } };
  } catch (error) {
    return refused(`GitHub App: ${appSaid(error)}`);
  }
};

function entry(op: Op): EntryOp {
  return async (request, ctx) => ctx.answer(await op(request, { api: apiOf(ctx.env), credential: credentialsOf(ctx.env), host: hostname() }));
}

export const ops: Record<string, EntryOp> = {
  status: entry(status),
  test: entry(testOp),
  set_token: entry(setToken),
  set_app: entry(setApp),
  use: entry(use),
  app_begin: entry(appBegin),
  app_convert: entry(appConvert),
  app_status: entry(appStatus),
  app_help: entry(appHelp),
  app_reach: entry(appReach),
  token_help: entry(tokenHelp),
  whoami: entry(whoami),
};
