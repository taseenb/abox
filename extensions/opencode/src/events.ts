// OpenCode's server events for the ask. OpenCode 2.4 keeps a text part only when it ends, so the session's
// messages hold an answer's text at its turn's end; its server publishes `session.text.delta` events as the model writes
// (not durable) on `GET /api/event`, an event stream that says `server.connected` first. The client's calls are bounded
// at a whole body (opencode.ts `boundedFetch`), which a stream never has: the feed is a plain fetch with the server's
// Basic auth, ended only by its signal. `textOf` builds one session's text from its deltas as `liveText` reads the
// session's messages; `openFeed` runs a feed for an ask and says whether it connected.

export interface OpenCodeEvent {
  type: string;
  data?: Record<string, unknown>;
}

/** A source of a server's events, ended by `signal`. */
export type EventSource = (signal: AbortSignal) => AsyncIterable<OpenCodeEvent>;

/** How long an ask waits for the feed's `server.connected` before it goes on with the polls alone. */
const CONNECT_MS = 5_000;
/** An event's text at most (OpenCode's client reads 16 MiB): its `data:` lines and the line not ended yet; a longer one
 * ends the feed (a server that never ends an event does not grow it without bound). */
const EVENT_MAX = 16 * 1024 * 1024;

const parsed = (text: string): OpenCodeEvent | null => {
  try {
    const value = JSON.parse(text) as unknown;
    return typeof value === "object" && value !== null && typeof (value as OpenCodeEvent).type === "string" ? (value as OpenCodeEvent) : null;
  } catch {
    return null;
  }
};

/** The events of the server at `baseUrl` (`/api/event`), its password's Basic auth: each `data:` block parsed. */
export function eventFeed(baseUrl: string, password: string): EventSource {
  const authorization = `Basic ${Buffer.from(`opencode:${password}`).toString("base64")}`;
  return async function* events(signal) {
    const res = await fetch(new URL("/api/event", baseUrl), { headers: { authorization, accept: "text/event-stream" }, signal });
    if (!res.ok || res.body === null) {
      await res.body?.cancel().catch(() => {});
      throw new Error(`OpenCode's events answered HTTP ${res.status}`);
    }
    const decoder = new TextDecoder();
    let buffer = "";
    let data: string[] = [];
    let held = 0; // the data lines' length
    try {
      for await (const chunk of res.body) {
        buffer += decoder.decode(chunk as Uint8Array, { stream: true });
        for (let at = buffer.indexOf("\n"); at >= 0; at = buffer.indexOf("\n")) {
          const line = buffer.slice(0, at).replace(/\r$/, "");
          buffer = buffer.slice(at + 1);
          if (line.startsWith("data:")) {
            data.push(line.slice(5).replace(/^ /, ""));
            held += line.length;
          } else if (line === "" && data.length > 0) {
            const event = parsed(data.join("\n"));
            data = [];
            held = 0;
            if (event !== null) yield event;
          }
          if (held > EVENT_MAX) throw new Error("an OpenCode event passed its bound");
        }
        if (held + buffer.length > EVENT_MAX) throw new Error("an OpenCode event passed its bound");
      }
    } catch (error) {
      // the signal ends the feed: no error then
      if (!signal.aborted) throw error;
    }
  };
}

/**
 * One session's text as its `session.text.delta` events build it: the last assistant message's text parts in their
 * order (`ordinal`), joined by a line break, leading spaces left out (as `liveText`); a new assistant message starts it
 * again. `add` gives the text after an event of this session's text, else null.
 */
export function textOf(sessionID: string): { add(event: OpenCodeEvent): string | null } {
  let message: unknown;
  const parts = new Map<number, string>();
  return {
    add(event) {
      const d = event.data;
      if (event.type !== "session.text.delta" || d?.sessionID !== sessionID || typeof d.delta !== "string") return null;
      if (d.assistantMessageID !== message) {
        message = d.assistantMessageID;
        parts.clear();
      }
      const ordinal = typeof d.ordinal === "number" ? d.ordinal : 0;
      parts.set(ordinal, (parts.get(ordinal) ?? "") + d.delta);
      return [...parts.entries()].sort(([a], [b]) => a - b).map(([, text]) => text).join("\n").trimStart();
    },
  };
}

export interface Feed {
  /** True once the server said it is connected; false when the feed failed, ended or said nothing within its bound. */
  connected: Promise<boolean>;
  /** The feed still brings events. */
  live(): boolean;
  /** Ends the feed: no event reaches `each` after it. */
  close(): void;
}

/** Runs `source` for an ask: each event after `server.connected` goes to `each`; a failure is logged, never thrown. */
export function openFeed(source: EventSource, each: (event: OpenCodeEvent) => void, log: (event: Record<string, unknown>) => void,
  connectMs = CONNECT_MS): Feed {
  const stop = new AbortController();
  let running = true;
  let say: (connected: boolean) => void = () => {};
  const connected = new Promise<boolean>((resolve) => {
    say = resolve;
  });
  const timer = setTimeout(() => say(false), connectMs);
  timer.unref();
  void (async () => {
    try {
      for await (const event of source(stop.signal)) {
        if (stop.signal.aborted) break;
        if (event.type === "server.connected") {
          clearTimeout(timer);
          say(true);
        } else each(event);
      }
    } catch (error) {
      if (!stop.signal.aborted) {
        log({ level: "debug", msg: "the ask's OpenCode events ended: the polls go on", error: error instanceof Error ? error.message : String(error) });
      }
    } finally {
      running = false;
      clearTimeout(timer);
      say(false);
    }
  })();
  return {
    connected,
    live: () => running && !stop.signal.aborted,
    close: () => stop.abort(),
  };
}
