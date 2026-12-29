/**
 * The credentials by mode: GITHUB_AUTH (`app` or `token`) and CREDENTIALS_DIRECTORY with `github_token` or
 * `github_app_key` (`app_id=N`, a line, then the key). A missing credential is a source whose every call is an `auth`
 * failure with the command that seals one.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { Log } from "../../lib/log.ts";
import type { Redactor } from "../../lib/redact.ts";
import type { TokenSource, TokenUse } from "../api/types.ts";
import { GitHubAuthError } from "../http/errors.ts";
import { appOf } from "./app.ts";
import { AppTokens } from "./app-tokens.ts";
import { HINTS } from "./hints.ts";
import { PatTokens } from "./token.ts";

/** The credentials' names in $CREDENTIALS_DIRECTORY; the unit loads each only once it is sealed. */
const TOKEN_CREDENTIAL = "github_token";
const APP_KEY_CREDENTIAL = "github_app_key";

/** A credential the service was not given: every GitHub call is an `auth` failure, its hint the setup that connects the box. */
class MissingCredential implements TokenSource {
  readonly missing = true;
  readonly rejectedHint = HINTS.notConnected;
  private readonly name: string;

  constructor(name: string) {
    this.name = name;
  }

  async token(): Promise<string> {
    throw new GitHubAuthError(`no ${this.name} credential is sealed for the github extension`, this.rejectedHint);
  }
}

function readCredential(env: NodeJS.ProcessEnv, name: string): string | undefined {
  const dir = env.CREDENTIALS_DIRECTORY;
  if (!dir) return undefined;
  try {
    const value = readFileSync(join(dir, name), "utf8");
    return value.trim() === "" ? undefined : value;
  } catch {
    return undefined;
  }
}

interface EnvTokensOptions {
  redactor: Redactor;
  log?: Log;
  api?: string;
}

/**
 * The token source that GITHUB_AUTH (`app` or `token`) and the credentials make: a token's (`github_token`), the App's
 * (each minted token held by the redactor until an hour past its expiry), or, without the credential, one whose every
 * call says so.
 */
export function tokensFromEnv(env: NodeJS.ProcessEnv, options: EnvTokensOptions): TokenSource {
  const auth = env.GITHUB_AUTH;
  if (auth === "token") {
    const token = readCredential(env, TOKEN_CREDENTIAL)?.trim();
    if (token === undefined) return new MissingCredential(TOKEN_CREDENTIAL);
    options.redactor.hold(token);
    return new PatTokens(token);
  }
  if (auth === "app") {
    const key = readCredential(env, APP_KEY_CREDENTIAL);
    if (key === undefined) return new MissingCredential(APP_KEY_CREDENTIAL);
    const app = appOf(key, options.api === undefined ? {} : { api: options.api });
    return new AppTokens({
      app,
      onToken: (token, expiresAt) => options.redactor.hold(token, expiresAt),
      ...(options.log ? { log: options.log } : {}),
    });
  }
  throw new Error(`GITHUB_AUTH must be app or token, got ${JSON.stringify(auth ?? "")}`);
}

/** `tokens`, each token it hands out held by the redactor first (no failure may echo the one it was given). */
export function holding(tokens: TokenSource, redactor: Redactor): TokenSource {
  const held: TokenSource = {
    async token(repo: string | null, use: TokenUse): Promise<string> {
      if (tokens.grant) {
        const grant = await tokens.grant(repo, use);
        redactor.hold(grant.token, grant.expiresAt);
        return grant.token;
      }
      const token = await tokens.token(repo, use);
      redactor.hold(token);
      return token;
    },
    ...(tokens.rejectedHint !== undefined ? { rejectedHint: tokens.rejectedHint } : {}),
  };
  const renew = tokens.renew?.bind(tokens);
  if (renew) held.renew = renew;
  const window = tokens.window?.bind(tokens);
  if (window) held.window = window;
  return held;
}
