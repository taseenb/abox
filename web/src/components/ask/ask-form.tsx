import { CircleStop, Eraser, SendHorizontal } from "lucide-react";
import { useId, useState, type FormEvent, type KeyboardEvent, type Ref } from "react";

import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/controls";
import { Textarea } from "@/components/ui/fields";
import { cn } from "@/lib/cn";

import { QUESTION_MAX, TOO_LONG, useAsk } from "./ask-state";

/**
 * The question box of the panel and of the Ask page: the 4000-character limit checked here, with the CLI's sentence; while a
 * question is being answered, Stop in place of Ask; Clear beside them once the thread has a question. The panel sends
 * with Ctrl/Cmd+Enter (Enter is a new line); the page sends with Enter too (Shift+Enter a new line), and its box grows
 * with the question to about eight lines.
 */

/** ⌘ on Apple's systems, Ctrl elsewhere: the key that sends with Enter. */
const MOD = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.userAgent) ? "⌘" : "Ctrl";

/** ⌘ is a hair in the monospace face: the text face draws it at a readable size. */
const ModKey = () => <Kbd className={MOD === "⌘" ? "font-sans text-body" : undefined}>{MOD}</Kbd>;

export function AskForm({
  draft,
  onDraft,
  layout,
  field,
}: {
  draft: string;
  onDraft: (draft: string) => void;
  layout: "panel" | "page";
  /** The question's field, for a host that puts text in it (the page's examples). */
  field?: Ref<HTMLTextAreaElement>;
}) {
  const { entries, waiting, busy, ask, stop, clear } = useAsk();
  const [refusal, setRefusal] = useState<string | null>(null);
  const refusalId = useId();
  const page = layout === "page";
  const send = (form: HTMLFormElement | null) => {
    const question = draft.trim();
    if (question === "" || busy) return;
    if ([...question].length > QUESTION_MAX) {
      setRefusal(TOO_LONG);
      return;
    }
    ask(question);
    onDraft("");
    form?.querySelector("textarea")?.focus();
  };
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    send(event.currentTarget);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    // an Enter that ends a composition (an input method's) is the composition's
    if (event.key !== "Enter" || event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.ctrlKey || event.metaKey || (page && !event.shiftKey && !event.altKey)) {
      event.preventDefault();
      send(event.currentTarget.form);
    }
  };
  return (
    <form onSubmit={onSubmit} className="space-y-2">
      <Textarea
        ref={field}
        data-autofocus
        aria-label="Question"
        rows={page ? 2 : 3}
        placeholder="Ask about abox or this box"
        value={draft}
        aria-invalid={refusal !== null}
        aria-describedby={refusal !== null ? refusalId : undefined}
        onChange={(event) => {
          onDraft(event.target.value);
          setRefusal(null);
        }}
        onKeyDown={onKeyDown}
        className={cn("resize-none", page && "field-sizing-content min-h-16 max-h-48")}
      />
      {refusal !== null ? (
        <p id={refusalId} role="alert" className="text-meta text-destructive">
          {refusal}
        </p>
      ) : null}
      <div className="flex items-center gap-2">
        <p className="flex items-center gap-1 text-label text-muted-foreground max-sm:hidden">
          {page ? (
            <>
              <Kbd>Enter</Kbd>
              <span className="mr-2 ml-1">to ask</span>
              <Kbd>Shift</Kbd>
              <Kbd>Enter</Kbd>
              <span className="ml-1">for a new line</span>
            </>
          ) : (
            <>
              <ModKey />
              <Kbd>Enter</Kbd>
              <span className="ml-1">to ask</span>
            </>
          )}
        </p>
        <div className="ml-auto flex items-center gap-2">
          {entries.length > 0 ? (
            <Button variant="ghost" size="sm" onClick={clear}>
              <Eraser />
              Clear
            </Button>
          ) : null}
          {busy ? (
            <Button variant="outline" size="sm" disabled={!waiting} onClick={stop}>
              <CircleStop />
              Stop
            </Button>
          ) : (
            <Button type="submit" size="sm" disabled={draft.trim() === ""}>
              <SendHorizontal />
              Ask
            </Button>
          )}
        </div>
      </div>
    </form>
  );
}
