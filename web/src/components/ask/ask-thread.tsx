import { CircleStop, Eraser, RotateCcw } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { ErrorBoundary } from "@/components/error-boundary";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/controls";
import { Spinner } from "@/components/ui/spinner";
import { KIND_ICONS } from "@/lib/icons";
import { Markdown } from "@/lib/markdown";

import { Proposals, proposalsOf } from "./ask-proposals";
import { useAsk, type AskEntry } from "./ask-state";

/**
 * The thread as the panel and the Ask page draw it: each question in a bubble on the right, its answer under it
 * (Markdown drawn as elements, then its model and cost, then the changes it proposes), a failure as an alert in the
 * operation's own words. What a stopped or failed question had so far stays above its line.
 */

export const EXAMPLES = ["How do I add a repository?", "Why does no run start?", "Which model does each role use?"];

export const costLine = (model: string, costUSD: number, unpriced: boolean): string => `model ${model} · ${unpriced ? "unpriced" : `$${costUSD.toFixed(4)}`}`;

/** What was masked in the question before it was sent (the CLI's answer says the same). */
export const maskedLine = (n: number): string =>
  n === 1 ? "1 value that looked like a key was masked before it was sent." : `${n} values that looked like keys were masked before they were sent.`;

/** The seconds since `since`, counted every second. */
function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  return <span className="tabular-nums">{Math.max(0, Math.floor((now - since) / 1000))} s</span>;
}

function AskAgain({ question }: { question: string }) {
  const { ask, busy } = useAsk();
  return (
    <Button variant="outline" size="xs" className="mt-1" disabled={busy} onClick={() => ask(question)}>
      <RotateCcw />
      Ask again
    </Button>
  );
}

const SoFar = ({ text }: { text: string }) => (text !== "" ? <Markdown text={text} /> : null);

function Reply({ entry }: { entry: AskEntry }) {
  switch (entry.state) {
    case "waiting":
      return (
        <div className="space-y-2">
          <SoFar text={entry.text} />
          <p className="flex items-center gap-2 text-meta text-muted-foreground">
            <Spinner size="sm" />
            <span role="status">Asking abox</span>
            <span aria-hidden="true">·</span>
            <Elapsed since={entry.since} />
          </p>
        </div>
      );
    case "answered":
      return (
        <div className="space-y-2">
          <Markdown text={entry.answer.text} />
          <p className="text-label text-muted-foreground">{costLine(entry.answer.model, entry.answer.costUSD, entry.answer.unpriced)}</p>
          {(entry.answer.masked ?? 0) > 0 ? <p className="text-label text-muted-foreground">{maskedLine(entry.answer.masked ?? 0)}</p> : null}
          <Proposals proposals={proposalsOf(entry.answer.proposals)} />
        </div>
      );
    case "failed":
      return (
        <div className="space-y-2">
          <SoFar text={entry.text} />
          <Alert variant="danger" title={entry.failure.detail}>
            {entry.failure.hint !== null ? <p>{entry.failure.hint}</p> : null}
            {entry.failure.retry ? <AskAgain question={entry.question} /> : null}
          </Alert>
        </div>
      );
    case "stopped":
      return (
        <div className="space-y-2">
          <SoFar text={entry.text} />
          <div className="space-y-1">
            <p className="flex items-center gap-2 text-meta text-muted-foreground">
              <CircleStop aria-hidden="true" className="size-3.5 shrink-0" />
              {entry.text === "" ? "Stopped before the answer" : "Stopped. The answer is incomplete."}
            </p>
            <AskAgain question={entry.question} />
          </div>
        </div>
      );
  }
}

/**
 * An answer the renderer could not draw (it is bounded against hostile text: this is the last guard). The thread outlives
 * the panel and the page, so closing or leaving would not get past it: Clear does.
 */
function ThreadFailed({ error }: { error: Error }) {
  const { clear } = useAsk();
  return (
    <Alert variant="danger" title="An answer could not be shown">
      <p>The answer hit an unexpected error: {error.message}. Asking changed nothing on the box. Clear the thread to continue.</p>
      <Button variant="outline" size="xs" className="mt-1" onClick={clear}>
        <Eraser />
        Clear the thread
      </Button>
    </Alert>
  );
}

/**
 * Told when the last exchange changes (a question asked, then its outcome; with `growing`, each piece of its answer
 * drawn too), and on the first draw: the panel brings its start into view, the page follows unless its reader scrolled
 * up.
 */
export type Follow = (last: HTMLElement, entry: AskEntry) => void;

/** The questions and answers, behind a boundary of their own. */
export function Thread({ follow, growing = false }: { follow: Follow; growing?: boolean }) {
  return (
    <ErrorBoundary fallback={(error) => <ThreadFailed error={error} />}>
      <Exchanges follow={follow} growing={growing} />
    </ErrorBoundary>
  );
}

function Exchanges({ follow, growing }: { follow: Follow; growing: boolean }) {
  const { entries } = useAsk();
  const last = useRef<HTMLLIElement>(null);
  const lastEntry = entries.at(-1);
  const grown = growing && lastEntry?.state === "waiting" ? lastEntry.text.length : 0;
  const told = useRef(follow);
  useLayoutEffect(() => {
    told.current = follow;
  });
  useEffect(() => {
    if (last.current !== null && lastEntry !== undefined) told.current(last.current, lastEntry);
    // the last exchange's identity and state (and, growing, its text's length), not its object: an answer drawn again is no news
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lastEntry?.id, lastEntry?.state, grown]);
  return (
    <ol aria-label="Questions and answers" className="space-y-6">
      {entries.map((entry) => (
        <li key={entry.id} ref={entry === lastEntry ? last : undefined} className="scroll-mt-4 space-y-3">
          <div className="flex justify-end pl-8">
            <p className="min-w-0 rounded-lg bg-raised px-3 py-2 text-body whitespace-pre-wrap break-words">{entry.question}</p>
          </div>
          <Reply entry={entry} />
        </li>
      ))}
    </ol>
  );
}

/** The empty thread: what ask is, and three questions to start with (`onPick` asks one, or puts it in the box). */
export function Examples({ onPick, disabled = false }: { onPick: (question: string) => void; disabled?: boolean }) {
  return (
    <EmptyState
      icon={KIND_ICONS.ask}
      title="Ask about abox or this box"
      action={
        <div className="flex flex-col items-center gap-2">
          {EXAMPLES.map((question) => (
            <Button key={question} variant="outline" size="sm" disabled={disabled} onClick={() => onPick(question)}>
              {question}
            </Button>
          ))}
        </div>
      }
    >
      The abox agent&apos;s model answers from abox&apos;s skills and from facts about this box. The facts never include a secret. Asking changes nothing on the box.
    </EmptyState>
  );
}
