import { act, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiFailure } from "@/lib/api";
import { fakeBodyStreams } from "@/test-stream";

import { AskProvider, failureOf, useAsk } from "./ask-state";

/** The ask thread's rules apart from the panel and the page: which failures are final, one question at a time, cancelling, the answer as it comes. */

const outcome = (detail: string, status: number, kind?: string) => new ApiFailure("http", detail, status, undefined, undefined, kind);

describe("failureOf", () => {
  it("reads the outcome, never the words: abox's refusal and a bad request are final, a model's failure may pass", () => {
    expect(failureOf(outcome("the model acme/big cannot answer: no key. Run abox model set abox REF to choose another", 403, "refused")).retry).toBe(false);
    expect(failureOf(outcome("this box's harness does not answer questions", 403, "refused")).retry).toBe(false);
    expect(failureOf(outcome("the question is empty", 400, "bad-request")).retry).toBe(false);
    // a model's words that name a command are still its failure: asking again may work
    expect(failureOf(outcome("the model did not answer: overloaded; run abox doctor later", 502, "failed")).retry).toBe(true);
    expect(failureOf(outcome("no answer within 120 s: ask again", 502, "failed")).retry).toBe(true);
    expect(failureOf(new ApiFailure("unreachable", "the web service did not answer")).retry).toBe(true);
  });
});

/** Hands the thread, as each render sees it, to the test. */
function Probe({ see }: { see: (thread: ReturnType<typeof useAsk>) => void }) {
  see(useAsk());
  return null;
}

/** The thread with a fake `api.stream` whose calls stay open until a test settles them. */
function threadWithStreams() {
  const calls = fakeBodyStreams();
  let thread: ReturnType<typeof useAsk> | null = null;
  const view = render(
    <AskProvider>
      <Probe see={(seen) => (thread = seen)} />
    </AskProvider>,
  );
  const now = (): ReturnType<typeof useAsk> => {
    if (thread === null) throw new Error("no thread");
    return thread;
  };
  return { calls, now, view };
}

/** The animation frames asked for, run when the test says. */
function frames() {
  const waiting = new Map<number, FrameRequestCallback>();
  let next = 0;
  vi.stubGlobal("requestAnimationFrame", (draw: FrameRequestCallback) => {
    next += 1;
    waiting.set(next, draw);
    return next;
  });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => waiting.delete(id));
  return {
    get pending() {
      return waiting.size;
    },
    run: () => {
      const now = [...waiting.values()];
      waiting.clear();
      act(() => now.forEach((draw) => draw(0)));
    },
  };
}

const CANCELLED = () => outcome("cancelled", 409, "cancelled");
const ANSWER = { text: "the whole answer", model: "acme/model-large", costUSD: 0, unpriced: true };

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("the ask thread", () => {
  it("asks abox.ask_stream, one question at a time, even two asked in the same moment", () => {
    const { calls, now } = threadWithStreams();
    act(() => {
      now().ask("first");
      now().ask("second");
    });
    expect(calls.map((call) => [call.name, call.args])).toEqual([["abox.ask_stream", { question: "first" }]]);
  });

  it("draws the answer's pieces as they come, at most once per frame, then the answer", async () => {
    const drawn = frames();
    const { calls, now } = threadWithStreams();
    act(() => now().ask("first"));
    act(() => {
      calls[0]?.delta("Run ");
      calls[0]?.delta("`abox repos add`");
    });
    // two pieces, one frame asked for, nothing drawn yet
    expect([drawn.pending, now().entries[0]]).toMatchObject([1, { state: "waiting", text: "" }]);
    drawn.run();
    expect(now().entries[0]).toMatchObject({ state: "waiting", text: "Run `abox repos add`" });
    act(() => calls[0]?.delta(", then sync."));
    drawn.run();
    expect(now().entries[0]).toMatchObject({ state: "waiting", text: "Run `abox repos add`, then sync." });
    // the answer is the box's whole text, whatever the pieces said
    await act(async () => calls[0]?.resolve(ANSWER));
    expect(now().entries[0]).toMatchObject({ state: "answered", answer: { text: "the whole answer" } });
    expect(drawn.pending).toBe(0);
  });

  it("keeps the text so far on a failure, and calls a stream that ends with no answer a failure", async () => {
    frames();
    const { calls, now } = threadWithStreams();
    act(() => now().ask("first"));
    act(() => calls[0]?.delta("half an"));
    await act(async () => calls[0]?.reject(outcome("the model did not answer: overloaded", 502, "failed")));
    expect(now().entries[0]).toMatchObject({ state: "failed", text: "half an", failure: { detail: "the model did not answer: overloaded", retry: true } });

    act(() => now().ask("second"));
    await act(async () => calls[1]?.resolve(undefined));
    expect(now().entries[1]).toMatchObject({ state: "failed", text: "", failure: { detail: "the box's answer is not what this page expects" } });
  });

  it("stops the question being answered: its entry keeps the text so far at once, and the next waits until the box let it go", async () => {
    frames();
    const { calls, now } = threadWithStreams();
    act(() => now().ask("first"));
    expect(now().waiting).toBe(true);
    // a piece not yet drawn is kept too
    act(() => calls[0]?.delta("so far"));
    act(() => now().stop());
    expect(calls[0]?.signal?.aborted).toBe(true);
    expect(now().entries).toMatchObject([{ state: "stopped", text: "so far" }]);
    expect([now().waiting, now().busy]).toEqual([false, true]);
    act(() => now().ask("second"));
    expect(calls).toHaveLength(1);
    // an answer that arrives anyway does not undo the stop
    await act(async () => calls[0]?.resolve({ text: "late", model: "acme/model-large", costUSD: 0, unpriced: true }));
    expect(now().entries).toMatchObject([{ state: "stopped", text: "so far" }]);
    expect(now().busy).toBe(false);
    act(() => now().ask("second"));
    expect(calls.map((call) => call.args)).toEqual([{ question: "first" }, { question: "second" }]);
  });

  it("clears the thread and cancels the question being answered", async () => {
    const drawn = frames();
    const { calls, now } = threadWithStreams();
    act(() => now().ask("first"));
    act(() => calls[0]?.delta("so far"));
    act(() => now().clear());
    expect(calls[0]?.signal?.aborted).toBe(true);
    expect(now().entries).toEqual([]);
    drawn.run();
    await act(async () => calls[0]?.reject(CANCELLED()));
    expect([now().entries, now().busy]).toEqual([[], false]);
  });

  it("cancels the question being answered when the thread goes (a sign-out) and when the tab closes, not when the browser keeps the page", () => {
    const first = threadWithStreams();
    act(() => first.now().ask("first"));
    first.view.unmount();
    expect(first.calls[0]?.signal?.aborted).toBe(true);

    const second = threadWithStreams();
    act(() => second.now().ask("second"));
    const signal = second.calls[0]?.signal;
    window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true }));
    expect(signal?.aborted).toBe(false);
    window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: false }));
    expect(signal?.aborted).toBe(true);
  });
});
