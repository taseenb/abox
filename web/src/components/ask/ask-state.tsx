import type { OpAskAnswer } from "@api/types";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { api, ApiFailure } from "@/lib/api";
import { maskQuestion } from "@/lib/mask";

/**
 * This tab's ask thread: its questions and answers, in a React context that app.tsx holds, so the header's panel and
 * the Ask page show the same one. Nothing is stored: a reload or a sign-out empties it, and so does Clear; closing the
 * panel keeps it. One question at a time (the box's harness answers one): Stop, Clear, a sign-out and a closed tab
 * cancel the one being answered, and its model's turn ends. A stopped or failed question keeps the text so far.
 */

/** The longest question the operation takes, in characters (cli/internal/ask: QuestionMax). */
export const QUESTION_MAX = 4000;
/** The form's refusal of a longer one: the CLI's sentence (askcmd), as the web writes a sentence. */
export const TOO_LONG = `The question is longer than ${QUESTION_MAX} characters. Ask a shorter one.`;

/** Why a question has no answer: the operation's own words, a next step when they name none, and whether asking again may help. */
export interface AskFailure {
  detail: string;
  hint: string | null;
  retry: boolean;
}

interface Asked {
  id: number;
  question: string;
  /** When it was sent (ms): the waiting line counts the seconds from here. */
  since: number;
}

/** `text`: the answer's pieces so far, as the box sent them (masked by it). */
export type AskEntry =
  | (Asked & { state: "waiting"; text: string })
  | (Asked & { state: "answered"; answer: OpAskAnswer })
  | (Asked & { state: "failed"; failure: AskFailure; text: string })
  | (Asked & { state: "stopped"; text: string });

interface AskThread {
  entries: AskEntry[];
  /** A question is being answered: its entry waits. */
  waiting: boolean;
  /** A question's request is still open: being answered, or stopped and not yet ended. No other is sent until it ends. */
  busy: boolean;
  ask: (question: string) => void;
  /** Cancels the question being answered; its entry says it was stopped, under the text so far. */
  stop: () => void;
  /** Empties the thread, and cancels the question being answered. */
  clear: () => void;
}

/**
 * By the operation's outcome, never its words: abox refused it (no harness, the harness down, signed out, no model, too
 * long, another being answered) or the request was bad, and asking again the same way does not help; the model failed
 * (`failed`: a provider's error, a rate limit, an overload, no answer in time) or the box was not reached, and it may.
 * The next step is the one the box sends with its refusal (no model: the Models page), if any.
 */
export function failureOf(error: unknown): AskFailure {
  const detail = error instanceof Error && error.message !== "" ? error.message : "the question was not answered";
  const failure = error instanceof ApiFailure ? error : undefined;
  const outcome = failure?.outcome;
  return { detail, hint: failure?.hint ?? null, retry: outcome !== "refused" && outcome !== "bad-request" };
}

const isAnswer = (value: unknown): value is OpAskAnswer => {
  const a = value as Partial<OpAskAnswer> | null;
  return typeof a?.text === "string" && typeof a.model === "string" && typeof a.costUSD === "number" && typeof a.unpriced === "boolean";
};

/** Calls `draw` at the next animation frame (a frame's time where there is none); the call returned cancels it. */
function nextFrame(draw: () => void): () => void {
  if (typeof requestAnimationFrame === "function") {
    const frame = requestAnimationFrame(draw);
    return () => cancelAnimationFrame(frame);
  }
  const timer = setTimeout(draw, 16);
  return () => clearTimeout(timer);
}

/** The question whose request is open: aborting it cancels the operation on the box; `draw` puts the text so far in its entry now. */
interface Asking {
  controller: AbortController;
  draw: () => void;
}

const AskContext = createContext<AskThread | null>(null);

export function AskProvider({ children }: { children: ReactNode }) {
  const [entries, setEntries] = useState<AskEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const next = useRef(0);
  const live = useRef(true);
  /** The question whose request is open (null: none). */
  const asking = useRef<Asking | null>(null);
  useEffect(() => {
    live.current = true;
    // a closed tab cancels its question, as far as the browser lets the page say so; a page it keeps to come back to does not
    const onHide = (event: PageTransitionEvent) => {
      if (!event.persisted) asking.current?.controller.abort();
    };
    window.addEventListener("pagehide", onHide);
    return () => {
      live.current = false;
      window.removeEventListener("pagehide", onHide);
      asking.current?.controller.abort();
    };
  }, []);

  const ask = useCallback((typed: string) => {
    if (asking.current !== null) return;
    const controller = new AbortController();
    next.current += 1;
    // a pasted key never leaves the browser (the box's operation masks again): the thread shows what was sent
    const { text: question, masked } = maskQuestion(typed);
    const asked: Asked = { id: next.current, question, since: Date.now() };
    // the answer's pieces so far, put in the entry at most once per frame: its Markdown is drawn again each time
    let text = "";
    let drawn = 0;
    let frame: (() => void) | null = null;
    let answer: unknown = null;
    const draw = () => {
      frame?.();
      frame = null;
      if (!live.current || drawn === text.length) return;
      drawn = text.length;
      const now = text;
      setEntries((all) => all.map((one) => (one.id === asked.id && one.state === "waiting" ? { ...one, text: now } : one)));
    };
    asking.current = { controller, draw };
    setBusy(true);
    setEntries((all) => [...all, { ...asked, state: "waiting", text: "" }]);
    // only an entry still waiting takes the outcome: a stopped one keeps saying so, a cleared one is gone
    const settle = (entry: AskEntry) => {
      frame?.();
      frame = null;
      asking.current = null;
      if (!live.current) return;
      setBusy(false);
      setEntries((all) => all.map((one) => (one.id === entry.id && one.state === "waiting" ? entry : one)));
    };
    const onEvent = (name: string, data: unknown) => {
      if (name === "delta" && typeof data === "string") {
        text += data;
        frame ??= nextFrame(draw);
      } else if (name === "answer") answer = data;
    };
    api.stream("abox.ask_stream", { question }, { signal: controller.signal, onEvent }).then(
      () => {
        const got = answer;
        settle(
          isAnswer(got)
            ? { ...asked, state: "answered", answer: { ...got, masked: masked + (got.masked ?? 0) } }
            : { ...asked, state: "failed", failure: { detail: "the box's answer is not what this page expects", hint: null, retry: true }, text },
        );
      },
      (error: unknown) => settle({ ...asked, state: "failed", failure: failureOf(error), text }),
    );
  }, []);
  const stop = useCallback(() => {
    const current = asking.current;
    if (current === null || current.controller.signal.aborted) return;
    // a piece not yet drawn is kept too
    current.draw();
    current.controller.abort();
    setEntries((all) => all.map((one): AskEntry => (one.state === "waiting" ? { id: one.id, question: one.question, since: one.since, state: "stopped", text: one.text } : one)));
  }, []);
  const clear = useCallback(() => {
    asking.current?.controller.abort();
    setEntries([]);
  }, []);
  const waiting = entries.some((entry) => entry.state === "waiting");
  const thread = useMemo(() => ({ entries, waiting, busy, ask, stop, clear }), [entries, waiting, busy, ask, stop, clear]);
  return <AskContext.Provider value={thread}>{children}</AskContext.Provider>;
}

export function useAsk(): AskThread {
  const thread = useContext(AskContext);
  if (thread === null) throw new Error("useAsk outside an AskProvider");
  return thread;
}
