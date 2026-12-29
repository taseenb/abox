import { Check, Eye } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type { OpProposal } from "@api/types";

import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";

import { ProposalReview, reviewable, type Applied } from "./proposal-review";

/**
 * An answer's proposals under it: each one's summary, its command, and Review, which opens its operation's own dialog
 * (its plan first; only that dialog's Apply applies anything). A proposal this page has no Review for is a command to
 * run in a terminal. An applied one says so for as long as the thread is shown here.
 */

/** The answer's proposals this page can draw: each one's words strings (the box's answer is read, not trusted). */
export const proposalsOf = (proposals: unknown): OpProposal[] =>
  Array.isArray(proposals)
    ? proposals.filter((p): p is OpProposal => {
        const q = p as Partial<OpProposal> | null;
        return typeof q?.op === "string" && typeof q.command === "string" && typeof q.summary === "string";
      })
    : [];

export const proposesLine = (n: number): string =>
  `The answer proposes ${n === 1 ? "1 change" : `${n} changes`}. Each is applied only after you review its plan and apply it.`;

/** What an applied proposal's row says: a status that takes the focus of the Review button it replaces. */
function AppliedNote({ applied }: { applied: Applied }) {
  const said = useRef<HTMLParagraphElement>(null);
  useEffect(() => said.current?.focus(), []);
  return (
    <p
      ref={said}
      role="status"
      tabIndex={-1}
      className={applied.variant === "warning" ? "text-meta text-warning" : "flex items-center gap-1 text-meta text-success"}
    >
      {applied.variant === "warning" ? null : <Check aria-hidden="true" className="size-3.5" />}
      {applied.text}
    </p>
  );
}

export function Proposals({ proposals }: { proposals: OpProposal[] }) {
  const [reviewing, setReviewing] = useState<number | null>(null);
  const [applied, setApplied] = useState<ReadonlyMap<number, Applied>>(new Map());
  if (proposals.length === 0) return null;
  const open = reviewing === null ? undefined : proposals[reviewing];
  return (
    <section aria-label="Proposed changes" className="space-y-2 rounded-lg border border-border p-3">
      <p className="text-meta text-muted-foreground">{proposesLine(proposals.length)}</p>
      <ul className="space-y-3">
        {proposals.map((p, i) => {
          const done = applied.get(i);
          return (
            <li key={i} className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0 space-y-1">
                <p>{p.summary}</p>
                <Code className="break-all">{p.command}</Code>
              </div>
              {done !== undefined ? (
                <AppliedNote applied={done} />
              ) : reviewable(p) ? (
                <Button variant="outline" size="xs" aria-label={`Review: ${p.summary}`} onClick={() => setReviewing(i)}>
                  <Eye />
                  Review
                </Button>
              ) : (
                <p className="text-meta text-muted-foreground">Run it from a terminal.</p>
              )}
            </li>
          );
        })}
      </ul>
      {open !== undefined && reviewing !== null ? (
        <ProposalReview
          proposal={open}
          onClose={() => setReviewing(null)}
          onApplied={(said) => setApplied((all) => new Map(all).set(reviewing, said))}
        />
      ) : null}
    </section>
  );
}
