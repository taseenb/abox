import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";

import { coreWrite, extOpsOf, ownHarnessRefusal, pageMayAsk, pagesOf, subscriptionRefusal } from "../extensions.js";
import type { BoxIdentity, SessionView } from "../observe/types.js";
import { errorMessage } from "../util.js";
import { MAX_IN_FLIGHT as MAX_OPS_IN_FLIGHT, OP_ID, type HelperAnswer, type Operations } from "./admin.js";
import { handleApi, type ApiDeps } from "./api.js";
import { Auth, checkProof, FRESH_LOGIN_SECONDS, sessionDigest, type Session } from "./auth.js";
import { callbackArgs, callbackPage, callbackShapes, FLOW_ID, FLOW_SCRIPT, formCsp, formPage, Handoffs, RETURN_PATH } from "./handoff.js";
import {
  allowedHost,
  applySecurityHeaders,
  cookieName,
  HttpError,
  isJsonContentType,
  jsonOf,
  methodNotAllowed,
  originMatches,
  PAGE_CSP,
  parseCookies,
  readBody,
  sendError,
  sendJson,
  sendJsonTo,
  sessionCookie,
} from "./http.js";
import { OPS, type OpSpec } from "./ops.js";
import { serveStatic } from "./static.js";
import { STREAM_BODY_MAX_BYTES, Streams, streamArgs } from "./stream.js";

/**
 * The web server: Node `http` on `127.0.0.1` only, no framework. Every request passes the same gate in order: security
 * headers, the Host allow-list, the method, then the route. A `POST` needs a JSON content type and a matching `Origin`;
 * every `/api` route but the login needs the session: its cookie, and a proof that the page made for this one request
 * (auth.ts); the session probe says whether there is one. Writes are `POST /api/ops/<op>`: session, allow-list, a
 * fresh login for a sensitive operation, then the helper (`X-Abox-Via: ask` marks an answer's proposal, for an
 * operation the allow-list says `proposed`). A logout ends the session's streams. A stream
 * is `GET /api/stream/<op>`, or `POST` for one whose arguments are a body (session, then the helper). An extension's
 * page is served from `/x/<id>/` with a sandbox CSP of its own: static files, never run here.
 */

interface WebServerOptions {
  port: number;
  /** systemd holds the port (`abox-web.socket`, fd 0) so no other account takes it; not 127.0.0.1:`port`: closed unserved. */
  listenFd?: number;
  staticDir: string;
  pagesDir: string;
  api: ApiDeps;
  auth: Auth;
  ops: Operations;
  allow?: Readonly<Record<string, OpSpec>>;
  /** `{Etc}/ext-ops.json`: the extensions' operations, the allow-list's second part (read each request: apply rewrites it). */
  extOpsPath?: string;
  version: string;
  box?: BoxIdentity;
  flows?: Handoffs;
  requestTimeoutMs?: number;
  log: (event: Record<string, unknown>) => void;
}

export interface WebServer {
  server: Server;
  start(): Promise<number>;
  stop(): Promise<void>;
}

const BIND_ADDRESS = "127.0.0.1";

export function createWebServer(options: WebServerOptions): WebServer {
  let port = options.port;
  const { auth, log } = options;

  const box: BoxIdentity = options.box ?? { hostname: "", install_id: null };
  const cookie = cookieName(box.install_id);
  const sessionOf = (req: IncomingMessage): string | undefined => parseCookies(req.headers.cookie).get(cookie);
  /** The session that a request proves: its cookie, and its proof over what the server acts on. A proof sent again is a 409. */
  const proven = (req: IncomingMessage, body: string): { token: string; session: Session } | null => {
    const token = sessionOf(req);
    const session = auth.validate(token);
    if (session === null || token === undefined) return null;
    const { "x-abox-proof": proof, "x-abox-page": page = "", "x-abox-via": via = "" } = req.headers;
    const said = checkProof(session, proof, { method: req.method ?? "", host: req.headers.host ?? "", target: req.url ?? "", page: String(page), via: String(via), body });
    if (said === "used") throw new HttpError(409, "this request was already answered: send it again");
    return said === "ok" ? { token, session } : null;
  };
  /** The same for a request with a body, which is read only for a live session's cookie. */
  const provenBody = async (req: IncomingMessage, max?: number): Promise<{ token: string; session: Session; text: string } | null> => {
    if (auth.validate(sessionOf(req)) === null) return null;
    const text = await readBody(req, max);
    const held = proven(req, text);
    return held === null ? null : { ...held, text };
  };
  const flows = options.flows ?? new Handoffs();
  const streams = new Streams({ ops: options.ops, auth });
  /** The static core rows, then the installed extensions' (which never name a core namespace: extOpsOf). */
  const allowList = (): Readonly<Record<string, OpSpec>> =>
    options.allow ?? (options.extOpsPath === undefined ? OPS : { ...extOpsOf(options.extOpsPath), ...OPS });

  async function post(req: IncomingMessage, res: ServerResponse, pathname: string): Promise<void> {
    if (!isJsonContentType(req.headers["content-type"])) return sendError(res, 415, "content type must be application/json");
    if (!originMatches(req.headers.origin, req.headers.host)) return sendError(res, 403, "foreign origin");
    if (pathname === "/api/logout") {
      const body = await provenBody(req);
      if (body === null) return sendError(res, 401, "not logged in");
      const { token } = body;
      auth.logout(token);
      streams.endSession(token);
      return sendJson(res, 200, { ok: true }, { "Set-Cookie": sessionCookie(cookie, "", 0) });
    }
    const op = /^\/api\/ops\/([^/]+)$/.exec(pathname)?.[1];
    if (op !== undefined) return operation(req, res, op);
    const streamed = /^\/api\/stream\/([^/]+)$/.exec(pathname)?.[1];
    if (streamed !== undefined) return bodyStream(req, res, streamed);
    if (pathname !== "/api/login") return methodNotAllowed(res, "GET");
    const body = jsonOf(await readBody(req)) as { grant?: unknown } | null;
    const result = auth.login(typeof body === "object" && body !== null ? body.grant : undefined);
    if (result.ok) {
      log({ level: "info", msg: "login" });
      return sendJson(res, 200, { ok: true, secret: result.secret }, { "Set-Cookie": sessionCookie(cookie, result.session, result.maxAgeSeconds) });
    }
    log({ level: "warn", msg: "login refused", status: result.status });
    if (result.status === 429) return sendError(res, 429, "too many attempts", { "Retry-After": String(result.retryAfterSeconds) });
    if (result.status === 500) return sendError(res, 500, "login is unavailable");
    return sendError(res, 401, "login failed");
  }

  async function operation(req: IncomingMessage, res: ServerResponse, op: string): Promise<void> {
    const body = await provenBody(req);
    if (body === null) return sendError(res, 401, "not logged in");
    const { token, session } = body;
    const allow = allowList();
    const spec = Object.hasOwn(allow, op) ? allow[op] : undefined;
    if (spec === undefined || spec.callback === true || spec.stream === true) return sendError(res, 404, "no such operation");
    const refused = pageRefusal(req.headers["x-abox-page"], op);
    if (refused !== null) {
      log({ level: "warn", msg: "page operation refused", op });
      return sendError(res, 403, refused);
    }
    // an answer's proposal's plan or apply (the Ask page's Review): its audit line says via "ask"
    const via = req.headers["x-abox-via"];
    if (via !== undefined && (via !== "ask" || spec.proposed !== true || req.headers["x-abox-page"] !== undefined)) {
      return sendError(res, 400, "X-Abox-Via: ask is abox's own web UI's, for an operation an answer may propose");
    }
    if (spec.sensitive && !auth.fresh(session)) {
      return sendJson(res, 403, { error: "fresh_login", detail: `this needs a login of the last ${FRESH_LOGIN_SECONDS / 60} minutes: open a fresh link` });
    }
    const args = jsonOf(body.text);
    const asker = req.headers["x-abox-page"];
    if (asker !== undefined) {
      const page = pagesOf(options.api.extensionsPath).find((candidate) => candidate.id === asker);
      const why = subscriptionRefusal(page, op, args) ?? ownHarnessRefusal(page, op, args);
      if (why !== null) {
        log({ level: "warn", msg: "page operation refused", op });
        return sendError(res, 403, why);
      }
    }
    if (spec.handoff !== undefined) return handoff(req, res, op, spec, args, token, session);
    const reply = await options.ops.run(op, spec, args, token, session, undefined, via === "ask");
    return sendJsonTo(req, res, reply.status, reply.body);
  }

  /**
   * `POST /api/stream/<op>`: a `body` stream (abox.ask_stream), its arguments the request's JSON body (at most
   * STREAM_BODY_MAX_BYTES), read with fetch's body reader: no reconnection asks it again. After `post()`'s content type
   * and `Origin`: the route, then a GET's checks (the session, the page's own site) and a write's (abox's own
   * UI or a page that may ask it). Its browser's going closes the helper's side, which cancels it.
   */
  async function bodyStream(req: IncomingMessage, res: ServerResponse, op: string): Promise<void> {
    const allow = allowList();
    const spec = Object.hasOwn(allow, op) ? allow[op] : undefined;
    if (spec === undefined || spec.stream !== true) return sendError(res, 404, "no such stream");
    if (spec.body !== true) return methodNotAllowed(res, "GET");
    const body = await provenBody(req, STREAM_BODY_MAX_BYTES);
    if (body === null) return sendError(res, 401, "not logged in");
    const { token, session } = body;
    const site = req.headers["sec-fetch-site"];
    if (site !== undefined && site !== "same-origin") return sendError(res, 403, "a stream is for the page's own site");
    const refused = pageRefusal(req.headers["x-abox-page"], op);
    if (refused !== null) {
      log({ level: "warn", msg: "page operation refused", op });
      return sendError(res, 403, refused);
    }
    const args = jsonOf(body.text);
    if (typeof args !== "object" || args === null || Array.isArray(args)) return sendError(res, 400, "the arguments are not a JSON object");
    return streams.serve(res, op, spec, args as Record<string, unknown>, token, session);
  }

  /**
   * The UI's page broker names the page that asks (`X-Abox-Page: ID`): a page asks only what its manifest declares
   * (`web.ops`, as the summary has it), never another extension's operation and never a core write (a harness's page
   * may write the box's harness's admin tree, and seal its own subscription provider's key: `subscriptionRefusal`, once
   * the arguments are read). A request without the header is the UI's own.
   */
  function pageRefusal(header: string | string[] | undefined, op: string): string | null {
    if (header === undefined) return null;
    if (typeof header !== "string" || !/^[a-z][a-z0-9-]{1,31}$/.test(header)) return "not a page's id";
    const page = pagesOf(options.api.extensionsPath).find((candidate) => candidate.id === header);
    if (coreWrite(op, page ?? {})) return "a page asks abox's reads only (a write is its own extension's op)";
    if (Object.hasOwn(OPS, op) && OPS[op]?.no_page === true) return "abox's own web UI asks it, never an extension's page";
    if (Object.hasOwn(OPS, op) && OPS[op]?.own_harness === true && page?.own_harness !== true) return "Only a harness's own page can read its sign-in.";
    if (!pageMayAsk(header, op, page ?? {})) return `a page may not ask another extension's operation`;
    if (page === undefined || !page.ops.includes(op)) return `the page of ${header} does not declare ${op}`;
    return null;
  }

  /** A hand-off's begin: the helper gets the page's own origin (never the browser's word); the browser gets the flow's id. */
  async function handoff(req: IncomingMessage, res: ServerResponse, op: string, spec: OpSpec, body: unknown, token: string, session: Session): Promise<void> {
    if (body !== null && (typeof body !== "object" || Array.isArray(body))) return sendError(res, 400, "the arguments are not an object");
    const { return_path: returnPath, ...args } = (body ?? {}) as Record<string, unknown>;
    if (typeof returnPath !== "string" || !RETURN_PATH.test(returnPath)) return sendError(res, 400, "return_path must be an extension's page: /settings/x/<id>");
    const callback = spec.handoff ?? "";
    const allow = allowList();
    if (!Object.hasOwn(allow, callback) || allow[callback]?.callback !== true) return sendError(res, 404, "no such operation");
    const owner = sessionDigest(token);
    const keep = (answer: HelperAnswer): HelperAnswer => {
      if (!answer.ok || refusal(answer.result)) return answer;
      const view = flows.keep(answer.result, owner, session.loginAt, callback, returnPath);
      return view === null ? { id: answer.id, ok: false, error: { kind: "failed", detail: "the admin helper's answer is not a begun hand-off" } } : { id: answer.id, ok: true, result: view };
    };
    const reply = await options.ops.run(op, spec, { ...args, return_origin: `http://${req.headers.host}` }, token, session, keep);
    return sendJsonTo(req, res, reply.status, reply.body);
  }

  /** An extension op's refusal (`{error}` and nothing else: it began no hand-off), passed on for its page to show. */
  function refusal(result: unknown): boolean {
    return typeof result === "object" && result !== null && Object.keys(result).length === 1 && typeof (result as { error?: unknown }).error === "string";
  }

  /** A present `Sec-Fetch-Site` that is not same-origin is a 403 before the helper is dialled. */
  async function stream(req: IncomingMessage, res: ServerResponse, url: URL, op: string, token: string, session: Session): Promise<void> {
    const site = req.headers["sec-fetch-site"];
    if (site !== undefined && site !== "same-origin") return sendError(res, 403, "a stream is for the page's own site");
    const allow = allowList();
    const spec = Object.hasOwn(allow, op) ? allow[op] : undefined;
    if (spec === undefined || spec.stream !== true) return sendError(res, 404, "no such stream");
    if (spec.body === true) return methodNotAllowed(res, "POST");
    const args = streamArgs(url.searchParams.get("args"), req.headers["last-event-id"]);
    if (typeof args === "string") return sendError(res, 400, args);
    return streams.serve(res, op, spec, args, token, session);
  }

  function sendPage(res: ServerResponse, status: number, html: string): void {
    res.writeHead(status, { "Content-Type": "text/html; charset=utf-8", "Content-Length": Buffer.byteLength(html), "Cache-Control": "no-store" });
    res.end(html);
  }

  /** No session (the other site's redirect is a cross-site navigation); nothing of the query is logged. */
  async function handoffCallback(res: ServerResponse, query: URLSearchParams): Promise<void> {
    if (!flows.allowCallback(query.get("state"))) {
      log({ level: "warn", msg: "handoff callback", outcome: "rate-limited" });
      return sendPage(res, 429, callbackPage(null, "Too many answers at once: reload this page in a minute."));
    }
    const params = callbackShapes(query.get("code"), query.get("state"));
    if (params === null) {
      log({ level: "warn", msg: "handoff callback", outcome: "not-an-answer" });
      return sendPage(res, 400, callbackPage(null, "This is not an answer to a hand-off begun here."));
    }
    if (options.ops.inFlight() >= MAX_OPS_IN_FLIGHT) {
      return sendPage(res, 429, callbackPage(null, "The box is busy with other operations: reload this page in a moment."));
    }
    const flow = flows.take(params.state);
    if (flow === null) {
      log({ level: "warn", msg: "handoff callback", outcome: "no-flow" });
      return sendPage(res, 400, callbackPage(null, "No hand-off is pending here with this answer, or its 15 minutes have passed: start again from Settings."));
    }
    const allow = allowList();
    const spec = Object.hasOwn(allow, flow.callback) ? allow[flow.callback] : undefined;
    if (spec?.callback !== true) return sendPage(res, 404, callbackPage(null, "This box cannot finish the hand-off from the browser."));
    const reply = await options.ops.runAs(flow.callback, spec, callbackArgs(flow, params), flow.owner, flow.loginAt);
    const id = (reply.body as { id?: unknown }).id;
    log({ level: "info", msg: "handoff callback", outcome: "finishing" });
    if (typeof id !== "string") return sendPage(res, 503, callbackPage(null, "The box could not take the answer now: start again from Settings."));
    return sendPage(res, 200, callbackPage(`${flow.returnPath}?op=${id}`, "The answer is in: the box is finishing it…"));
  }

  /**
   * An extension's page: its own files, sandboxed in an opaque origin, framed by the UI alone. Only a module script's
   * CORS fetch (`Origin: null`, `Sec-Fetch-Dest: script`) gets CORS; `Vary` keeps the two answers apart in a cache.
   */
  function servePage(req: IncomingMessage, res: ServerResponse, id: string, rest: string): void {
    res.setHeader("Content-Security-Policy", PAGE_CSP);
    res.setHeader("X-Frame-Options", "SAMEORIGIN");
    res.setHeader("Vary", "Origin, Sec-Fetch-Dest");
    if (req.headers.origin === "null" && req.headers["sec-fetch-dest"] === "script") res.setHeader("Access-Control-Allow-Origin", "null");
    const file = serveStatic(join(options.pagesDir, id), rest, { app: false });
    res.writeHead(file.status, file.headers);
    res.end(req.method === "HEAD" ? undefined : file.body);
  }

  async function handle(req: IncomingMessage, res: ServerResponse): Promise<void> {
    applySecurityHeaders(res);
    if (!allowedHost(req.headers.host)) return sendError(res, 421, "misdirected request");
    const method = req.method ?? "";
    if (method !== "GET" && method !== "HEAD" && method !== "POST") return methodNotAllowed(res, "GET, HEAD, POST");

    let url: URL;
    try {
      url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    } catch {
      return sendError(res, 400, "bad request target");
    }
    const pathname = url.pathname;

    if (pathname === "/healthz") {
      if (method === "POST") return methodNotAllowed(res, "GET, HEAD");
      return sendJson(res, 200, { ok: true, version: options.version });
    }

    if (pathname === "/api" || pathname.startsWith("/api/")) {
      if (method === "POST") return post(req, res, pathname);
      if (method !== "GET") return methodNotAllowed(res, "GET");
      if (pathname === "/api/handoff/callback") return handoffCallback(res, url.searchParams);
      const held = proven(req, "");
      if (pathname === "/api/session") {
        const session = held?.session ?? null;
        const iso = (ms: number): string => new Date(ms).toISOString();
        const view: SessionView =
          session === null
            ? { authenticated: false, expires_at: null, login_at: null, fresh_until: null }
            : {
                authenticated: true,
                expires_at: iso(session.expires),
                login_at: iso(session.loginAt),
                fresh_until: iso(session.loginAt + FRESH_LOGIN_SECONDS * 1000),
              };
        return sendJson(res, 200, view);
      }
      if (held === null) return sendError(res, 401, "not logged in");
      const { token, session } = held;
      const streamed = /^\/api\/stream\/([^/]+)$/.exec(pathname)?.[1];
      if (streamed !== undefined) return stream(req, res, url, streamed, token, session);
      const polled = /^\/api\/ops\/([^/]+)$/.exec(pathname)?.[1];
      if (polled !== undefined) {
        const reply = OP_ID.test(polled) ? options.ops.poll(polled, token) : null;
        return reply === null ? sendError(res, 404, "no such operation") : sendJsonTo(req, res, reply.status, reply.body);
      }
      const result = await handleApi(options.api, { version: options.version, port, box }, pathname, url.searchParams);
      return sendJson(res, result.status, result.body);
    }

    if (method === "POST") return methodNotAllowed(res, "GET, HEAD");
    const page = /^\/x\/([a-z][a-z0-9-]{1,31})(\/.*)$/.exec(pathname);
    if (page !== null) return servePage(req, res, page[1] as string, page[2] as string);
    if (pathname === "/handoff/flow.js") {
      res.writeHead(200, { "Content-Type": "text/javascript; charset=utf-8", "Content-Length": Buffer.byteLength(FLOW_SCRIPT), "Cache-Control": "no-store" });
      res.end(method === "HEAD" ? undefined : FLOW_SCRIPT);
      return;
    }
    if (pathname === "/handoff/new") {
      const token = sessionOf(req);
      const id = url.searchParams.get("flow") ?? "";
      const flow = auth.validate(token) === null || token === undefined || !FLOW_ID.test(id) ? null : flows.forSession(id, sessionDigest(token));
      if (flow === null) return sendPage(res, 404, callbackPage(null, "No hand-off is pending from this session, or its 15 minutes have passed: start again from Settings."));
      res.setHeader("Content-Security-Policy", formCsp(flow.postUrl));
      return sendPage(res, 200, formPage(flow));
    }
    const file = serveStatic(options.staticDir, pathname);
    res.writeHead(file.status, file.headers);
    res.end(method === "HEAD" ? undefined : file.body);
  }

  const checking = options.requestTimeoutMs === undefined ? {} : { connectionsCheckingInterval: Math.max(50, Math.floor(options.requestTimeoutMs / 3)) };
  const server = createServer(checking, (req, res) => {
    handle(req, res).catch((error: unknown) => {
      if (error instanceof HttpError) {
        if (!res.headersSent) sendError(res, error.status, error.message);
        return;
      }
      log({ level: "error", msg: "request failed", error: errorMessage(error) });
      if (!res.headersSent) sendError(res, 500, "internal error");
      else res.destroy();
    });
  });
  server.requestTimeout = options.requestTimeoutMs ?? 15_000;
  server.headersTimeout = Math.min(10_000, server.requestTimeout);
  server.keepAliveTimeout = 5_000;
  server.maxHeadersCount = 50;

  return {
    server,
    start: () =>
      new Promise<number>((resolve, reject) => {
        server.once("error", reject);
        const listening = (): void => {
          const address = server.address() as AddressInfo | string | null;
          // Not loopback on the configured port: closed before serving.
          const wrong =
            address === null ||
            typeof address === "string" ||
            address.address !== BIND_ADDRESS ||
            address.family !== "IPv4" ||
            (options.listenFd !== undefined && address.port !== options.port);
          if (wrong) {
            server.close();
            const want = options.listenFd === undefined ? BIND_ADDRESS : `${BIND_ADDRESS}:${options.port}`;
            reject(new Error(`the web server is not bound to ${want}: ${JSON.stringify(address)}`));
            return;
          }
          port = address.port;
          resolve(address.port);
        };
        if (options.listenFd !== undefined) server.listen({ fd: options.listenFd }, listening);
        else server.listen(options.port, BIND_ADDRESS, listening);
      }),
    stop: () =>
      new Promise<void>((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      }),
  };
}
