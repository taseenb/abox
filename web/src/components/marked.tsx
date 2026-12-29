import { highlightParts } from "@/lib/trail-text";

/** Plain strings split into React text nodes: nothing is ever parsed as HTML. */
export function Marked({ text, query = "" }: { text: string; query?: string }) {
  return (
    <>
      {highlightParts(text, query).map((part, index) =>
        part.match ? (
          <mark key={index} className="rounded-sm bg-warning/25 text-foreground">
            {part.text}
          </mark>
        ) : (
          part.text
        ),
      )}
    </>
  );
}
