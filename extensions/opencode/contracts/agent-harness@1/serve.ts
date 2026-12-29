// agent-harness@1's service side over HTTP/1.1, the same for every harness: each route of the contract answered by a
// method of the harness, its errors as the contract's kinds, the ask's stream, and the idle exit (idle.ts). A harness
// carries it in its kit (scripts/dev/kit.mjs).
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

import { listen } from "../lib/listen.ts";
import { type Json, readJson, send } from "../lib/serve.ts";
import { serveAskStream } from "./ask.ts";
import { type IdleOptions, watchIdle } from "./idle.ts";
import { AGENT_HARNESS_OPERATIONS, type AgentHarness, type AskRequest, HARNESS_ERROR_STATUS, isHarnessError } from "./types.ts";

export type Log = (event: Json) => void;

const SOCKET_NAME = "agent-harness-1";
/** The GET arguments that are booleans. */
const BOOLEANS: ReadonlySet<string> = new Set(["context", "first", "wake"]);
const ROUTES: ReadonlyMap<string, keyof AgentHarness> = new Map(
  Object.entries(AGENT_HARNESS_OPERATIONS).map(([method, row]) => [`${row.route[0]} ${row.route[1]}`, method as keyof AgentHarness]),
);

export interface ServeOptions {
  /** The socket to listen on when systemd hands none. */
  socket: string;
  /** The harness, read at each request, as `secrets` are. */
  harness: AgentHarness;
  log?: Log;
  /** Values that no answer carries: an agent's tool can print one, and agentd does not hold them. */
  secrets: readonly string[];
  /** The idle exit: `onIdle` runs once the listener closed. None: the service serves until it is stopped. */
  idle?: IdleOptions;
  /** The text of an error that is no HarnessError. */
  errorText: (error: unknown) => string;
}

export interface Serving {
  at: string;
  close(): Promise<void>;
}

export async function serve(options: ServeOptions): Promise<Serving> {
  const { log = () => {}, idle } = options;
  /** Logs a failed request; its answer's body. */
  const failed = (op: string, error: unknown): Json => {
    const known = isHarnessError(error);
    const answer = { error: known ? error.message : options.errorText(error), kind: known ? error.kind : "unavailable" };
    log({ level: "warn", msg: "the request failed", op, ...answer });
    return known && error.hint !== undefined ? { ...answer, hint: error.hint } : answer;
  };
  const handle = async (req: IncomingMessage, res: ServerResponse): Promise<void> => {
    const { harness, secrets } = options;
    const url = new URL(req.url ?? "/", "http://agent-harness");
    const method = ROUTES.get(`${req.method} ${url.pathname}`);
    // an optional operation that the harness lacks is answered as no operation
    if (method === undefined || typeof harness[method] !== "function") {
      send(res, 404, { error: `${req.method} ${url.pathname} is not an operation of agent-harness@1`, kind: "rejected" }, secrets);
      return;
    }
    const arg: Json | null = req.method === "GET"
      ? Object.fromEntries([...url.searchParams].map(([name, value]) => [name, BOOLEANS.has(name) ? value === "true" : value]))
      : await readJson(req);
    if (arg === null) {
      send(res, 422, { error: "the body is not a JSON object", kind: "rejected" }, secrets);
      return;
    }
    // a request closed before its answer (its caller went) aborts what it asked: `ask` ends its model's turn
    const closed = new AbortController();
    res.once("close", () => {
      if (!res.writableFinished) closed.abort();
    });
    const gone = (): void => log({ level: "info", msg: "the request closed before its answer", op: method });
    if (method === "askStream") {
      const failure = await serveAskStream(res, (call) => harness.askStream!(arg as unknown as AskRequest, call), { signal: closed.signal, secrets });
      if (closed.signal.aborted) gone();
      else if (failure !== null) failed(method, failure);
      return;
    }
    try {
      const run = harness[method] as (arg: unknown, call: { signal: AbortSignal }) => Promise<unknown>;
      send(res, 200, await run.call(harness, arg, { signal: closed.signal }), secrets);
    } catch (error) {
      if (closed.signal.aborted) gone();
      else send(res, isHarnessError(error) ? HARNESS_ERROR_STATUS[error.kind] : 503, failed(method, error), secrets);
    }
  };
  const server = createServer((req, res) => {
    handle(req, res).catch((error: unknown) => {
      if (!res.headersSent) send(res, 503, { error: options.errorText(error), kind: "unavailable" }, options.secrets);
    });
  });
  const at = await listen(server, SOCKET_NAME, options.socket);
  const watch = idle === undefined ? null : watchIdle(server, { ...idle, onIdle: () => {
    at.release();
    idle.onIdle();
  } });
  return {
    at: at.at,
    close: () => new Promise<void>((resolve) => {
      watch?.stop();
      server.closeAllConnections();
      server.close(() => {
        at.release();
        resolve();
      });
    }),
  };
}
