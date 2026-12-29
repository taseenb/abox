/**
 * Server-sent events read from a response's body as they come (fetch's body reader and a streaming `TextDecoder`), for
 * `api.stream` and for the live streams (./stream.ts): an `EventSource` only GETs, and cannot send a request's proof.
 */

/** One event: its name (`message` when it names none) and its data, parsed as JSON. */
export interface SseEvent {
  name: string;
  data: unknown;
}

/** A line longer than this is no event of the box's: the read fails. */
export const SSE_LINE_MAX = 2 * 1024 * 1024;

/** The events that end a stream: the runner's `end` (`{reason}`) and `error` (`{kind, detail, hint?}`). */
const LAST = new Set(["end", "error"]);

/**
 * Hands each event to `onEvent` in order (`event:` and `data:` fields; a blank line dispatches; comments such as
 * `: beat` and `retry:` are ignored, and so is an event whose data is not JSON) until the first `end` or `error`, which is
 * returned and the body's reading cancelled. Null when the body ends without one. `onId` gets an event's `id:` once the
 * event is handed over.
 */
export async function readEvents(
  body: ReadableStream<Uint8Array> | null,
  onEvent: (name: string, data: unknown) => void,
  onId?: (id: string) => void,
): Promise<SseEvent | null> {
  if (body === null) return null;
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let pending = "";
  let name = "";
  let data: string[] = [];
  let id = "";
  /** A line's field; the event it ends, if it is a blank line after one. */
  const take = (line: string): SseEvent | null => {
    if (line === "") {
      const event = data.length > 0 ? { name: name === "" ? "message" : name, text: data.join("\n") } : null;
      const mark = id;
      name = "";
      data = [];
      id = "";
      if (event === null) return null;
      let parsed: unknown;
      try {
        parsed = JSON.parse(event.text);
      } catch {
        return null;
      }
      if (LAST.has(event.name)) return { name: event.name, data: parsed };
      onEvent(event.name, parsed);
      if (mark !== "") onId?.(mark);
      return null;
    }
    if (line.startsWith(":")) return null;
    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    const value = colon === -1 ? "" : line.slice(line[colon + 1] === " " ? colon + 2 : colon + 1);
    if (field === "event") name = value;
    else if (field === "data") data.push(value);
    else if (field === "id") id = value;
    return null;
  };
  try {
    for (;;) {
      const { done, value } = await reader.read();
      pending += done ? decoder.decode() : decoder.decode(value, { stream: true });
      let start = 0;
      for (let end = pending.indexOf("\n"); end !== -1; end = pending.indexOf("\n", start)) {
        const line = pending.slice(start, pending[end - 1] === "\r" ? end - 1 : end);
        start = end + 1;
        const last = take(line);
        if (last !== null) return last;
      }
      pending = pending.slice(start);
      if (pending.length > SSE_LINE_MAX) throw new Error("a line of the stream is too long");
      if (done) return null;
    }
  } finally {
    // the stream's end or a failure: the response is let go (the server's side ends with it)
    reader.cancel().catch(() => undefined);
  }
}
