/**
 * The one credential probe, read by the ops (`status`, `test`, `set_token`, `set_app`) and by the doctor's rows
 * (host/checks.ts): the token's (`GET /user`) and the App's (`GET /app` with its JWT).
 */
import { DEFAULT_API, rest } from "../http/rest.ts";
import { bodyMessage, isRateAnswer } from "../http/errors.ts";
import { extraPermissions, missingPermissions } from "./app-seal.ts";
import type { GitHubApp, Installation } from "./app.ts";

const PROBE_TIMEOUT_MS = 30_000;

/** What GitHub answered `GET /user` (a client's `ApiAnswer` or `rest`'s answer). */
interface UserAnswer {
  status: number;
  headers: Headers;
  text: string | null;
}

/** The token's probe: accepted, or why not; the login, the scopes and the expiry header when GitHub named them. */
interface TokenProbe {
  ok: boolean;
  /** Why the token is not accepted ("" when it is). */
  error: string;
  /** The token's login ("" when GitHub named none). */
  login: string;
  /** A classic token's scopes; null when GitHub sent no `X-OAuth-Scopes` header, as for a fine-grained token. */
  scopes: string[] | null;
  /** The expiry header's text ("" when there is none). */
  expires: string;
  /**
   * Set when GitHub did not read the token: its status (0: no answer). Only a 401 rejects the token; any other status
   * (a 5xx, a rate answer) says nothing about it.
   */
  status?: number;
  /** GitHub rate-limited the call (a 403 or 429 that says so). */
  rateLimited?: true;
}

const refused = (error: string, status: number, rateLimited = false): TokenProbe =>
  ({ ok: false, error, login: "", scopes: null, expires: "", status, ...(rateLimited ? { rateLimited: true as const } : {}) });

/** A probe GitHub did not answer as itself (no 401, no login): what the rows and `use` say instead of "rejected". */
export function unanswered(probe: TokenProbe): string {
  if (probe.rateLimited === true) return "GitHub rate-limited the token; try again later";
  return probe.status === 0 ? "GitHub did not answer" : `GitHub did not answer (HTTP ${probe.status ?? 0})`;
}

/**
 * `GET /user`'s answer read: a login is needed. A classic token without the `repo` scope is refused. A fine-grained
 * token sends no scopes header, so it is accepted here (its access is per repository).
 */
export function readTokenProbe(answer: UserAnswer): TokenProbe {
  if (answer.status === 401) return refused("GitHub rejected the token (HTTP 401)", 401);
  if (answer.status === 0) return refused("no answer from GitHub", 0);
  if (answer.status !== 200) {
    const rate = isRateAnswer(answer.status, bodyMessage(answer.text ?? ""), answer.headers);
    return refused(rate ? `GitHub rate-limited the token (HTTP ${answer.status})` : `GitHub answered HTTP ${answer.status}`, answer.status, rate);
  }
  let login = "";
  try {
    const value = (JSON.parse(answer.text ?? "") as { login?: unknown }).login;
    login = typeof value === "string" ? value : "";
  } catch {
    login = "";
  }
  if (login === "") return refused("GitHub's answer names no login", 200);
  const header = answer.headers.get("x-oauth-scopes");
  // trimmed items compared, never substrings
  const scopes = header === null ? null : header.split(",").map((s) => s.trim()).filter((s) => s !== "");
  const expires = (answer.headers.get("github-authentication-token-expiration") ?? "").trim();
  const probe: TokenProbe = { ok: true, error: "", login, scopes, expires };
  if (scopes !== null && !scopes.includes("repo")) return { ...probe, ok: false, error: "the token has no repo scope" };
  return probe;
}

/**
 * The classic scopes abox may use: `repo`, and `workflow` (the App's optional `workflows: write`, a change under
 * .github/workflows). GitHub adds no scope of its own to a classic token's header.
 */
const TOKEN_SCOPES: readonly string[] = ["repo", "workflow"];

/** A token's kind from its probe's scopes: none named is a fine-grained token. */
export const tokenKind = (scopes: string[] | null): "classic" | "fine-grained" => (scopes === null ? "fine-grained" : "classic");

/** A classic token's scopes abox does not need (none for a fine-grained token, which names none). */
export const extraScopes = (scopes: string[] | null): string[] => (scopes ?? []).filter((scope) => !TOKEN_SCOPES.includes(scope));

/** The hint after a classic token's extra scopes. */
export const NARROW_TOKEN = "Use a token with the repo scope only, or a fine-grained token";

/** The token's probe with the token itself (the ops): no answer is a refusal of its own. */
export async function probeToken(token: string, api: string = DEFAULT_API): Promise<TokenProbe> {
  const res = await rest({ url: `${api}/user`, bearer: token, timeoutMs: PROBE_TIMEOUT_MS });
  if (!res.answered) return refused("no answer from GitHub", 0);
  return readTokenProbe(res);
}

/** The App's probe: the App, its permissions against abox's, and its installations when asked. */
export interface AppProbe {
  app: Awaited<ReturnType<GitHubApp["app"]>>;
  /** The permissions abox needs that the App lacks. */
  missing: string[];
  /** The permissions the App has that abox does not need. */
  extra: string[];
  /** Its installations (null when not asked). */
  installations: Installation[] | null;
}

/** `GET /app` with the App's JWT, and its installations when `installations` is set; GitHub's refusal is thrown (an `AppError`). */
export async function probeApp(app: GitHubApp, options: { installations?: boolean } = {}): Promise<AppProbe> {
  const found = await app.app();
  const missing = missingPermissions(found.permissions);
  const extra = extraPermissions(found.permissions);
  const installations = options.installations ? (await app.installationList()).installations : null;
  return { app: found, missing, extra, installations };
}
