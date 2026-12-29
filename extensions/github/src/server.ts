/**
 * The github extension's service, its entry: it reads the environment, makes the credentials (auth/credentials.ts),
 * and serves trigger@1 and repo-host@1 (serve/serve.ts), each on its own Unix socket (systemd's trigger-1 and
 * repo-host-1, contracts/lib/listen.ts, else its two arguments):
 *
 *   node src/server.ts EVENTS_SOCKET REPO_HOST_SOCKET
 *
 * Without its credential it serves anyway: what needs GitHub answers `auth` with the command that seals one. It asks
 * GitHub nothing until asked. On a box systemd holds both sockets (root and the contract's group, 0660: who may
 * connect). The log is the journal, every token redacted. SIGTERM and SIGINT close both sockets, removing each only
 * while it is still this process's. Imported, it does nothing.
 */
import { exitAfterFlush, isMain } from "../contracts/lib/serve.ts";
import { jsonLog } from "../lib/log.ts";
import { Redactor } from "../lib/redact.ts";
import { errorMessage } from "../lib/text.ts";
import type { TokenSource } from "./api/types.ts";
import { tokensFromEnv } from "./auth/credentials.ts";
import { apiOf } from "./ops/ops.ts";
import { serve } from "./serve/serve.ts";

async function main(argv: readonly string[], env: NodeJS.ProcessEnv): Promise<void> {
  const [events, repoHost, ...rest] = argv;
  if (!events || !repoHost || rest.length > 0) {
    process.stderr.write("usage: node src/server.ts EVENTS_SOCKET REPO_HOST_SOCKET\n", () => process.exit(2));
    return;
  }
  const redactor = new Redactor();
  const log = jsonLog(redactor);
  let tokens: TokenSource;
  let api: string;
  try {
    api = apiOf(env);
    tokens = tokensFromEnv(env, { redactor, log, api });
  } catch (error) {
    log({ level: "error", msg: "the github extension cannot start", error: errorMessage(error) });
    exitAfterFlush(2);
    return;
  }
  const serving = await serve({ events, repoHost, tokens, api, log, redactor });
  // the handlers come before the "listening" line: whoever waits on that line may signal at once
  let stopping = false;
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      if (stopping) return;
      stopping = true;
      void serving.close().then(() => {
        log({ level: "info", msg: "stopped", signal });
        exitAfterFlush(0);
      });
    });
  }
  log({ level: "info", msg: "listening", events: serving.events, repo_host: serving.repoHost, auth: env.GITHUB_AUTH });
}

if (isMain(import.meta.url)) {
  main(process.argv.slice(2), process.env).catch((error: unknown) => {
    process.stdout.write(`${JSON.stringify({ level: "error", msg: "the github extension stopped", error: new Redactor().redact(errorMessage(error)) })}\n`);
    exitAfterFlush(1);
  });
}
