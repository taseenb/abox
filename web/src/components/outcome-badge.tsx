import { StatusBadge } from "@/components/ui/status";
import { blockClassLabel, shownWord } from "@/lib/outcome";
import { outcomeTone } from "@/lib/tones";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

/** A run's outcome as a status (its tone's icon and the word), and a blocked run's kind of stop beside it, in words. */
export function OutcomeBadge({ outcome, blockClass, words = NEUTRAL_WORDS }: { outcome: string; blockClass?: string | null; words?: Words }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      <StatusBadge tone={outcomeTone(outcome)}>{shownWord(outcome, words)}</StatusBadge>
      {outcome === "blocked" && blockClass != null ? <span className="text-label text-muted-foreground">{blockClassLabel(blockClass)}</span> : null}
    </span>
  );
}
