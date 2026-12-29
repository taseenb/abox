// A typed fake GitHub App for `AppTokens`' tests: each ask recorded, the test's answer returned, an `AppError` thrown.
import { AppError, type AppErrorKind } from "../src/http/errors.ts";
import type { AppIdentity, AppMinter } from "../src/auth/app-tokens.ts";
import type { MintedToken } from "../src/auth/app.ts";

/** One ask of the App: a token for a repository and a use (with the cached installation, if any), or its identity. */
export interface AppAsk {
  op: "token" | "whoami";
  repo?: string;
  use?: string;
  installation?: number;
}

export type AppAnswer = MintedToken | AppIdentity | AppError;

export interface FakeApp extends AppMinter {
  asks: AppAsk[];
}

/** The fake App: `answer` replies to each ask (its count from 1); an `AppError` reply is thrown. */
export function fakeApp(answer: (ask: AppAsk, n: number) => AppAnswer | Promise<AppAnswer>): FakeApp {
  const asks: AppAsk[] = [];
  const reply = async (ask: AppAsk): Promise<MintedToken | AppIdentity> => {
    asks.push(ask);
    const answered = await answer(ask, asks.length);
    if (answered instanceof AppError) throw answered;
    return answered;
  };
  return {
    asks,
    async mintUse(repo, use, installation) {
      return (await reply({ op: "token", repo, use, ...(installation > 0 ? { installation } : {}) })) as MintedToken;
    },
    async identity() {
      return (await reply({ op: "whoami" })) as AppIdentity;
    },
  };
}

/** A failure of `kind`, as the App throws it. */
export function appFailure(kind: string, detail = ""): AppError {
  return new AppError(kind as AppErrorKind, detail);
}

/** A minted token for `alice/site` (installation 7 unless given). */
export function minted(token: string, expiresAt: number | string, installation = 7, permissions: Record<string, string> | null = {}): MintedToken {
  return { token, expiresAt: typeof expiresAt === "number" ? new Date(expiresAt).toISOString() : expiresAt, installation, permissions };
}

/** The test App's identity: abox-test, its bot 4242. */
export const IDENTITY: AppIdentity = {
  app_id: 42,
  slug: "abox-test",
  name: "abox-test",
  bot_login: "abox-test[bot]",
  bot_id: 4242,
  permissions: { contents: "write", issues: "write", metadata: "read", pull_requests: "write" },
  events: [],
};
