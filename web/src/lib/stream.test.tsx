import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { json } from "@/test-server";
import { fakeStreams } from "@/test-stream";

import { streamPath, useEventStream, type StreamEnd } from "./stream";

function Probe({ url, log }: { url: string | null; log: Array<[string, unknown] | StreamEnd> }) {
  const state = useEventStream(url, ["entry", "gap"], { onEvent: (name, data) => log.push([name, data]), onEnd: (end) => log.push(end) });
  return <p>state: {state}</p>;
}

function Switch({ log }: { log: Array<[string, unknown] | StreamEnd> }) {
  const [on, setOn] = useState(true);
  return (
    <>
      <button type="button" onClick={() => setOn(!on)}>
        toggle
      </button>
      <Probe url={on ? "/api/stream/journal.follow?args=%7B%7D" : null} log={log} />
    </>
  );
}

describe("useEventStream", () => {
  afterEach(() => vi.useRealTimers());
  it("opens the url, hands on the named events, and closes when the url goes", () => {
    const opened = fakeStreams();
    const log: Array<[string, unknown] | StreamEnd> = [];
    render(<Switch log={log} />);
    expect(screen.getByText("state: connecting")).toBeInTheDocument();
    expect(opened.map((s) => s.url)).toEqual(["/api/stream/journal.follow?args=%7B%7D"]);
    const [source] = opened;
    source!.open();
    expect(screen.getByText("state: open")).toBeInTheDocument();
    source!.send("entry", { cursor: "c1", message: "one" });
    source!.send("gap", true);
    source!.send("other", { ignored: true });
    expect(log).toEqual([
      ["entry", { cursor: "c1", message: "one" }],
      ["gap", true],
    ]);
    fireEvent.click(screen.getByRole("button", { name: "toggle" }));
    expect(source!.closed).toBe(true);
    expect(screen.getByText("state: closed")).toBeInTheDocument();
  });

  it("a timeout end is asked again; a done end, the server's error and a lost line for good close it", () => {
    const opened = fakeStreams();
    const log: Array<[string, unknown] | StreamEnd> = [];
    const { rerender } = render(<Probe url="/s/1" log={log} />);
    opened[0]!.open();
    opened[0]!.send("end", { reason: "timeout" });
    expect(screen.getByText("state: reconnecting")).toBeInTheDocument();
    expect(opened[0]!.closed).toBe(false);
    opened[0]!.drop();
    expect(screen.getByText("state: reconnecting")).toBeInTheDocument();
    opened[0]!.open();
    expect(screen.getByText("state: open")).toBeInTheDocument();
    opened[0]!.send("end", { reason: "done" });
    expect(opened[0]!.closed).toBe(true);
    expect(screen.getByText("state: closed")).toBeInTheDocument();
    expect(log).toEqual([{ kind: "done", detail: "" }]);

    rerender(<Probe url="/s/2" log={log} />);
    opened[1]!.send("error", { kind: "busy", detail: "too many live streams" });
    expect(opened[1]!.closed).toBe(true);
    rerender(<Probe url="/s/3" log={log} />);
    opened[2]!.drop(true);
    expect(log.slice(1)).toEqual([
      { kind: "busy", detail: "too many live streams" },
      { kind: "closed", detail: "" },
    ]);
  });

  it("unmounting closes the stream", () => {
    const opened = fakeStreams();
    const { unmount } = render(<Probe url="/s/1" log={[]} />);
    unmount();
    expect(opened[0]!.closed).toBe(true);
  });

  it("asks a dropped stream again from its last event's id, and not one that the box refused", async () => {
    vi.useFakeTimers();
    const event = (id: string) => `id: ${id}\nevent: entry\ndata: {"cursor":"${id}"}\n\n`;
    const answers = [new Response(event("c1") + event("c2")), new Response('event: end\ndata: {"reason":"timeout"}\n\n'), json(401, { error: "not logged in" })];
    const asked: (string | undefined)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url: string, init: RequestInit) => {
        asked.push((init.headers as Record<string, string>)["Last-Event-ID"]);
        return answers.shift();
      }),
    );
    const log: Array<[string, unknown] | StreamEnd> = [];
    render(<Probe url="/s/1" log={log} />);
    for (const [ms, state] of [[0, "reconnecting"], [3_000, "reconnecting"], [3_000, "closed"]] as const) {
      await act(() => vi.advanceTimersByTimeAsync(ms));
      expect(screen.getByText(`state: ${state}`)).toBeInTheDocument();
    }
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(asked).toEqual([undefined, "c2", "c2"]);
    expect(log).toEqual([["entry", { cursor: "c1" }], ["entry", { cursor: "c2" }], { kind: "closed", detail: "" }]);
  });

  it("a stream's address carries its operation and its arguments as JSON", () => {
    expect(streamPath("journal.follow", { units: ["web"], after: "s=1;i=2" })).toBe(
      `/api/stream/journal.follow?args=${encodeURIComponent('{"units":["web"],"after":"s=1;i=2"}')}`,
    );
  });
});
