import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { provenFetch } from "./proof";
import { readEvents } from "./sse";

/** `GET /api/stream/<op>`, read with `fetch`: an `EventSource` cannot send the request's proof. A stream that ends for
 * `timeout`, or drops, is asked again from its last event's id, so nothing is missed; any other end, a named server
 * error and a refusal close it for good. Tests replace `streams.open`. */

export interface StreamSource {
  onOpen: () => void;
  /** Each event, the last one (`end`, `error`) too. */
  onEvent: (name: string, data: unknown) => void;
  /** The line is gone: `refused` when the box did not take it, else it is asked again. */
  onDrop: (refused: boolean) => void;
}

const RETRY_MS = 3_000;

function openStream(url: string, source: StreamSource): () => void {
  const controller = new AbortController();
  const { signal } = controller;
  const follow = async (): Promise<void> => {
    let after = "";
    while (!signal.aborted) {
      try {
        const headers: Record<string, string> = { Accept: "text/event-stream", ...(after === "" ? {} : { "Last-Event-ID": after }) };
        const response = await provenFetch(url, { method: "GET", headers, signal });
        if (signal.aborted) return;
        if (!response.ok) return source.onDrop(true);
        source.onOpen();
        const last = await readEvents(
          response.body,
          (name, data) => {
            if (!signal.aborted) source.onEvent(name, data);
          },
          (id) => {
            after = id;
          },
        );
        if (last !== null && !signal.aborted) source.onEvent(last.name, last.data);
      } catch {
        // not reached, or dropped while it was read
      }
      if (signal.aborted) return;
      source.onDrop(false);
      await new Promise((resolve) => setTimeout(resolve, RETRY_MS));
    }
  };
  void follow();
  return () => controller.abort();
}

export const streams = { open: openStream };

export type StreamState = "closed" | "connecting" | "open" | "reconnecting";

export interface StreamEnd {
  kind: string;
  detail: string;
}

export function streamPath(op: string, args: object): string {
  return `/api/stream/${encodeURIComponent(op)}?args=${encodeURIComponent(JSON.stringify(args))}`;
}

const text = (value: unknown, fallback: string): string => (typeof value === "string" && value !== "" ? value : fallback);

export interface StreamHandlers {
  onEvent: (name: string, data: unknown) => void;
  onEnd: (end: StreamEnd) => void;
}

export function useEventStream(url: string | null, names: readonly string[], handlers: StreamHandlers): StreamState {
  const [seen, setSeen] = useState<{ url: string | null; state: StreamState }>({ url: null, state: "closed" });
  const latest = useRef(handlers);
  useLayoutEffect(() => {
    latest.current = handlers;
  });
  const key = names.join(",");
  useEffect(() => {
    if (url === null) return undefined;
    let over = false;
    const set = (state: StreamState): void => {
      if (!over) setSeen({ url, state });
    };
    const end = (stop: StreamEnd): void => {
      if (over) return;
      set("closed");
      over = true;
      close();
      latest.current.onEnd(stop);
    };
    const wanted = new Set(key.split(","));
    const close = streams.open(url, {
      onOpen: () => set("open"),
      onEvent: (name, data) => {
        const said = (data ?? {}) as Record<string, unknown>;
        if (name === "end" && said.reason === "timeout") set("reconnecting");
        else if (name === "end") end({ kind: "done", detail: "" });
        else if (name === "error") end({ kind: text(said.kind, "failed"), detail: text(said.detail, "") });
        else if (!over && wanted.has(name)) latest.current.onEvent(name, data);
      },
      onDrop: (refused) => (refused ? end({ kind: "closed", detail: "" }) : set("reconnecting")),
    });
    return () => {
      over = true;
      close();
    };
  }, [url, key]);
  if (url === null) return "closed";
  return seen.url === url ? seen.state : "connecting";
}
