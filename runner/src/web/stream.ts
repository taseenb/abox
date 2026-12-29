import type { ServerResponse } from "node:http";

import { endOf, MAX_STREAMS, MAX_STREAMS_PER_SESSION, type Operations } from "./admin.js";
import { sessionDigest, type Auth, type Session } from "./auth.js";
import type { OpSpec } from "./ops.js";

/**
 * Live streams: a streaming operation of the admin helper, served as server-sent events (`retry: 3000` first; an
 * entry's cursor as its `id:` so a reconnecting browser sends `Last-Event-ID` and misses nothing; a beat as the comment
 * `: beat`). Past MAX_STREAMS or MAX_STREAMS_PER_SESSION: one `busy` error in a 200, an event as every other end is.
 * The session is checked at each line and its streams end at logout. A slow reader holds the helper back:
 * nothing piles up here.
 */

const STREAM_ARGS_MAX_BYTES = 4 * 1024;
/** A body stream's arguments (POST /api/stream/<op>, a JSON body): a question and its options with room to spare. */
export const STREAM_BODY_MAX_BYTES = 64 * 1024;
const RETRY_MS = 3_000;
/** An event's id: a journal cursor, printable ASCII, never a line break (an SSE field ends at one). */
const EVENT_ID = /^[!-~]{1,1024}$/;
const SESSION_ENDED = "the session has ended: log in again";

function sseEvent(name: string, data: unknown, id?: string): string {
  return `${id !== undefined ? `id: ${id}\n` : ""}event: ${name}\ndata: ${JSON.stringify(data)}\n\n`;
}

function sseOf(event: unknown): string {
  if (typeof event === "object" && event !== null && !Array.isArray(event)) {
    const keys = Object.keys(event);
    const name = keys[0];
    if (keys.length === 1 && name !== undefined && /^[a-z]{1,32}$/.test(name)) {
      const value = (event as Record<string, unknown>)[name];
      const cursor = typeof value === "object" && value !== null ? (value as { cursor?: unknown }).cursor : undefined;
      return sseEvent(name, value, typeof cursor === "string" && EVENT_ID.test(cursor) ? cursor : undefined);
    }
  }
  return sseEvent("message", event);
}

export function streamArgs(raw: string | null, lastEventId: string | string[] | undefined): Record<string, unknown> | string {
  let args: Record<string, unknown> = {};
  if (raw !== null) {
    if (Buffer.byteLength(raw) > STREAM_ARGS_MAX_BYTES) return `the arguments are longer than ${STREAM_ARGS_MAX_BYTES / 1024} KiB`;
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return "the arguments are not JSON";
    }
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) return "the arguments are not a JSON object";
    args = parsed as Record<string, unknown>;
  }
  if (lastEventId !== undefined && lastEventId !== "") {
    if (typeof lastEventId !== "string" || !EVENT_ID.test(lastEventId)) return "Last-Event-ID is not an event's id";
    args = { ...args, after: lastEventId };
  }
  return args;
}

interface OpenStream {
  owner: string;
  end(last: string): void;
}

export class Streams {
  private readonly options: { ops: Operations; auth: Auth };
  private readonly open = new Set<OpenStream>();

  constructor(options: { ops: Operations; auth: Auth }) {
    this.options = options;
  }

  async serve(res: ServerResponse, op: string, spec: OpSpec, args: Record<string, unknown>, token: string, session: Session): Promise<void> {
    res.writeHead(200, { "Content-Type": "text/event-stream; charset=utf-8", "Cache-Control": "no-store" });
    res.write(`retry: ${RETRY_MS}\n\n`);
    const owner = sessionDigest(token);
    const mine = [...this.open].filter((s) => s.owner === owner).length;
    if (this.open.size >= MAX_STREAMS || mine >= MAX_STREAMS_PER_SESSION) {
      // a question (a body stream) is asked again; a stream a page plays, played again
      const again = spec.body === true ? ", then ask again" : " and press play again";
      res.end(sseEvent("error", { kind: "busy", detail: `too many live streams: close one on another page${again}` }));
      return;
    }
    const controller = new AbortController();
    let live = true;
    const stream: OpenStream = {
      owner,
      end: (last) => {
        if (!live) return;
        live = false;
        this.open.delete(stream);
        controller.abort();
        if (!res.writableEnded && !res.destroyed) res.end(last);
      },
    };
    this.open.add(stream);
    res.on("close", () => {
      if (!live) return;
      live = false;
      this.open.delete(stream);
      controller.abort();
    });
    const send = (text: string): void | Promise<void> => {
      if (!live || res.write(text)) return undefined;
      return new Promise<void>((resolve) => {
        const go = (): void => {
          res.off("drain", go);
          res.off("close", go);
          resolve();
        };
        res.on("drain", go);
        res.on("close", go);
      });
    };
    const alive = (): boolean => {
      if (this.options.auth.validate(token) !== null) return true;
      stream.end(sseEvent("error", { kind: "session", detail: SESSION_ENDED }));
      return false;
    };
    const answer = await this.options.ops.stream(op, spec, args, owner, session.loginAt, {
      signal: controller.signal,
      onEvent: (event) => (alive() ? send(sseOf(event)) : undefined),
      onBeat: () => (alive() ? send(": beat\n\n") : undefined),
    });
    if (answer.ok) stream.end(sseEvent("end", { reason: endOf(answer.result) }));
    else {
      const { kind, detail, hint } = answer.error;
      stream.end(sseEvent("error", { kind, detail, ...(hint !== undefined && hint !== "" ? { hint } : {}) }));
    }
  }

  endSession(token: string | undefined): void {
    if (!token) return;
    const owner = sessionDigest(token);
    for (const stream of [...this.open]) if (stream.owner === owner) stream.end(sseEvent("error", { kind: "session", detail: SESSION_ENDED }));
  }
}
