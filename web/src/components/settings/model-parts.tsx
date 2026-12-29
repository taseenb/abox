import { Fragment } from "react";

import { Kbd } from "@/components/ui/controls";
import { StatusBadge } from "@/components/ui/status";
import { cn } from "@/lib/cn";
import type { KeyState } from "@/lib/models";
import type { Tone } from "@/lib/tones";

/** The pieces the Models page's tables and panels share. */

const KEY_TONE: Record<KeyState, Tone> = { sealed: "ok", "sign-in": "info", "no key": "warn" };

/** A provider's key: sealed on the box, the harness's own sign-in, or none yet. In a table's cell it takes no more
 * height than a line of text (a line-high box it overflows, centred), so a row with a badge is as high as one
 * without. */
export const KeyBadge = ({ state }: { state: KeyState }) => (
  <span className="flex h-5 items-center">
    <StatusBadge tone={KEY_TONE[state]}>{state}</StatusBadge>
  </span>
);

/** The keys a panel answers, as the terminal lists them: `↑↓ move · Enter choose`. */
export function KeyHints({ hints }: { hints: ReadonlyArray<readonly [string, string]> }) {
  return (
    <p className="hidden flex-wrap items-center gap-x-3 gap-y-1 text-label text-muted-foreground sm:flex">
      {hints.map(([keys, what]) => (
        <span key={keys} className="inline-flex items-center gap-1">
          <Kbd>{keys}</Kbd> {what}
        </span>
      ))}
    </p>
  );
}

/** A model's reference in monospace, wrapped only after a `/` (never inside `gpt-oss-20b`): a narrow column shrinks. */
export function RefText({ text, className }: { text: string; className?: string }) {
  const parts = text.split("/");
  return (
    <code className={cn("font-mono text-meta text-foreground", className)}>
      {parts.map((part, index) => (
        <Fragment key={index}>
          {index > 0 ? <wbr /> : null}
          <span className="whitespace-nowrap">
            {part}
            {index < parts.length - 1 ? "/" : ""}
          </span>
        </Fragment>
      ))}
    </code>
  );
}

/** A row with no model of its own: a role uses the default, the default and the small model have none. */
export const Unset = ({ slot }: { slot: string }) => <span className="text-muted-foreground">{slot === "default" || slot === "small" ? "none" : "= default"}</span>;
