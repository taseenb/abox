import { act } from "@testing-library/react";
import { vi } from "vitest";

import { api } from "@/lib/api";
import { streams, type StreamSource } from "@/lib/stream";

/** A live stream that a test drives: it sends events, drops the line or closes it, each inside act(). */
export class FakeStream {
  closed = false;

  constructor(
    readonly url: string,
    private readonly source: StreamSource,
  ) {}

  args(): Record<string, unknown> {
    return JSON.parse(new URL(this.url, "http://x").searchParams.get("args") ?? "{}") as Record<string, unknown>;
  }

  open(): void {
    act(() => this.source.onOpen());
  }

  send(type: string, data: unknown): void {
    act(() => this.source.onEvent(type, data));
  }

  sendAll(type: string, events: unknown[]): void {
    act(() => {
      for (const data of events) this.source.onEvent(type, data);
    });
  }

  drop(refused = false): void {
    act(() => this.source.onDrop(refused));
  }
}

export function fakeStreams(): FakeStream[] {
  const opened: FakeStream[] = [];
  vi.spyOn(streams, "open").mockImplementation((url, source) => {
    const stream = new FakeStream(url, source);
    opened.push(stream);
    return () => {
      stream.closed = true;
    };
  });
  return opened;
}

/** A body stream the fake `api.stream` keeps open: `delta` sends a piece, `resolve` the answer then the end, `reject` fails it. */
export interface BodyStream {
  name: string;
  args: unknown;
  signal: AbortSignal | undefined;
  delta: (text: string) => void;
  resolve: (answer: unknown) => void;
  reject: (error: unknown) => void;
}

/** `api.stream` faked (abox.ask_stream's): its calls, in order, stay open until a test settles them. */
export function fakeBodyStreams(): BodyStream[] {
  const calls: BodyStream[] = [];
  vi.spyOn(api, "stream").mockImplementation(
    (name, args, options) =>
      new Promise<void>((resolve, reject) =>
        calls.push({
          name,
          args,
          signal: options.signal,
          delta: (text) => options.onEvent("delta", text),
          resolve: (answer) => {
            options.onEvent("answer", answer);
            resolve();
          },
          reject,
        }),
      ),
  );
  return calls;
}
