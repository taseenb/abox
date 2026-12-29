import { Marked } from "@/components/marked";
import { CodeBlock } from "@/components/ui/code";
import { cn } from "@/lib/cn";
import { ellipsize, formatInt } from "@/lib/format";
import { highlightParts } from "@/lib/trail-text";

/** Rendered as text only. With `query`, a folded match starts open. */
const FOLD_AT = 160;

export function Folded({ text, className, label, query = "" }: { text: string; className?: string; label?: string; query?: string }) {
  if (text.length <= FOLD_AT && !text.includes("\n")) {
    return (
      <span className={cn("break-words whitespace-pre-wrap", className)}>
        <Marked text={text} query={query} />
      </span>
    );
  }
  const hit = highlightParts(text, query).some((part) => part.match);
  return (
    <details open={hit} className={cn("group min-w-0", className)}>
      <summary className="cursor-pointer break-words text-foreground marker:text-muted-foreground">
        <Marked text={ellipsize((text.split("\n", 1)[0] as string).trimEnd(), FOLD_AT)} query={query} />
        <span className="ml-2 text-label text-muted-foreground group-open:hidden">{label ?? `${formatInt(text.length)} characters`}</span>
      </summary>
      <CodeBlock scrolls aria-label="The whole text" className="mt-1 max-h-96 overflow-auto p-2 break-words whitespace-pre-wrap">
        <Marked text={text} query={query} />
      </CodeBlock>
    </details>
  );
}
