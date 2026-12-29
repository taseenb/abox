import { useEffect, useRef, useState } from "react";

import { AskForm } from "@/components/ask/ask-form";
import { useAsk } from "@/components/ask/ask-state";
import { Examples, Thread, type Follow } from "@/components/ask/ask-thread";
import { PageHeader } from "@/components/ui/layout";
import { KIND_ICONS } from "@/lib/icons";
import { useTitle } from "@/lib/title";

/**
 * The Ask page: this tab's thread (the header panel's) filling the page, the question box at the window's foot. The
 * page fills the window under the header (min-h-window), so the box sits at its foot when the thread is short and stays
 * there (sticky) when it is long. Clear is beside Ask, and takes the page back to its top.
 */

/** Under the sticky header (3.5 rem) and a gap: html's scroll-padding-top (index.css). */
const HEADROOM = 72;
/** How far above the thread's end a reader may be and still follow it. */
const SLACK = 48;

export function AskPage() {
  useTitle("Ask");
  const { entries } = useAsk();
  const [draft, setDraft] = useState("");
  const root = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  /** The reader is at the thread's end: a new answer is brought into view. Scrolling up stops it, scrolling back starts it. */
  const following = useRef(true);
  const behind = (): number => (root.current?.getBoundingClientRect().bottom ?? 0) - window.innerHeight;
  useEffect(() => {
    const onScroll = () => {
      following.current = behind() <= SLACK;
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    // after the shell's own focus on a navigation (its effect runs after this page's)
    queueMicrotask(() => field.current?.focus({ preventScroll: true }));
    return () => window.removeEventListener("scroll", onScroll);
  }, []);
  // a question asked is always followed; its answer as it grows, and its outcome, only when the reader is still at the
  // end. Each brings the exchange's start under the header when it is taller than the window, its end to the box otherwise
  const follow: Follow = (last, entry) => {
    if (entry.state === "waiting" && entry.text === "") following.current = true;
    if (!following.current) return;
    const by = Math.min(last.getBoundingClientRect().top - HEADROOM, behind());
    if (by !== 0) window.scrollTo({ top: window.scrollY + by });
  };
  // Clear (an emptied thread): the examples at the page's top, and the next question followed
  const had = useRef(entries.length > 0);
  useEffect(() => {
    if (entries.length === 0 && had.current) {
      following.current = true;
      window.scrollTo({ top: 0 });
    }
    had.current = entries.length > 0;
  }, [entries.length]);
  const pick = (question: string) => {
    setDraft(question);
    field.current?.focus();
  };
  return (
    <div ref={root} className="flex min-h-window flex-col gap-6">
      <PageHeader
        icon={KIND_ICONS.ask}
        title="Ask abox"
        description="Ask questions about abox and this box. The abox agent's model answers them."
      />
      <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col">{entries.length === 0 ? <div className="my-auto"><Examples onPick={pick} /></div> : <Thread follow={follow} growing />}</div>
      <div className="sticky bottom-0 mx-auto w-full max-w-3xl bg-background pt-2 pb-4">
        <AskForm draft={draft} onDraft={setDraft} layout="page" field={field} />
      </div>
    </div>
  );
}
