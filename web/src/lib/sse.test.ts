import { describe, expect, it } from "vitest";

import { readEvents, SSE_LINE_MAX } from "./sse";

/** A body that arrives in these chunks, as a network splits it (anywhere: inside a line, inside a character). */
function body(...chunks: (string | Uint8Array)[]): ReadableStream<Uint8Array> & { cancelled: boolean } {
  const encoder = new TextEncoder();
  let cancelled = false;
  const stream = new ReadableStream<Uint8Array>({
    pull(controller) {
      const chunk = chunks.shift();
      if (chunk === undefined) controller.close();
      else controller.enqueue(typeof chunk === "string" ? encoder.encode(chunk) : chunk);
    },
    cancel() {
      cancelled = true;
    },
  });
  return Object.defineProperty(stream, "cancelled", { get: () => cancelled }) as ReadableStream<Uint8Array> & { cancelled: boolean };
}

const read = async (stream: ReadableStream<Uint8Array>) => {
  const seen: [string, unknown][] = [];
  const last = await readEvents(stream, (name, data) => seen.push([name, data]));
  return { seen, last };
};

describe("readEvents", () => {
  it("hands each event its name and JSON data, in order, then returns the end and lets the body go", async () => {
    const stream = body('retry: 3000\n\nevent: delta\ndata: "Run "\n\n', ': beat\n\nevent: delta\ndata: "it"\n\nevent: answer\ndata: {"text":"Run it"}\n\n', 'event: end\ndata: {"reason":"done"}\n\nevent: delta\ndata: "after"\n\n');
    expect(await read(stream)).toEqual({
      seen: [
        ["delta", "Run "],
        ["delta", "it"],
        ["answer", { text: "Run it" }],
      ],
      last: { name: "end", data: { reason: "done" } },
    });
    expect(stream.cancelled).toBe(true);
  });

  it("reads lines and characters split across chunks, CRLF line ends, data over several lines, and a nameless event", async () => {
    const euro = new TextEncoder().encode('event: delta\r\ndata: "5 €"\r\n\r\n');
    const at = euro.indexOf(0xe2) + 1; // inside the euro sign's three bytes
    const { seen } = await read(body(euro.slice(0, at), euro.slice(at), "eve", 'nt: answer\ndata: {"a":\ndata: 1}\n', "\n", "data: 7\n\n"));
    expect(seen).toEqual([
      ["delta", "5 €"],
      ["answer", { a: 1 }],
      ["message", 7],
    ]);
  });

  it("returns an error event, skips data that is not JSON, and returns null for a body that ends without an end", async () => {
    expect(await read(body('event: delta\ndata: not json\n\nevent: error\ndata: {"kind":"failed","detail":"no answer","hint":"Ask again."}\n\n'))).toEqual({
      seen: [],
      last: { name: "error", data: { kind: "failed", detail: "no answer", hint: "Ask again." } },
    });
    expect(await read(body('event: delta\ndata: "half"\n\nevent: delta\ndata: "un'))).toEqual({ seen: [["delta", "half"]], last: null });
    expect(await readEvents(null, () => undefined)).toBeNull();
  });

  it("fails on a line longer than any event of the box's", async () => {
    await expect(read(body(`data: "${"x".repeat(SSE_LINE_MAX)}`))).rejects.toThrow("too long");
  });
});
