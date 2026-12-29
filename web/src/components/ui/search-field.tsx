import { Search, X } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState, type InputHTMLAttributes, type KeyboardEvent } from "react";

import { cn } from "@/lib/cn";

import { TextInput } from "./fields";
import { Spinner } from "./spinner";

export interface SearchFieldProps extends Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "defaultValue" | "onChange" | "type" | "className"> {
  /** The field's name, read out (its label is visually hidden: the placeholder says what to type). */
  label: string;
  /** The query in force. The field takes it again when it changes from outside (another role chosen, a reset). */
  value: string;
  /** The typed text, `delay` ms after the last key; at once when the field is cleared. */
  onSearch: (query: string) => void;
  /** The search runs (the caller's request is in flight): the spinner shows, as it does while the typing settles. */
  searching?: boolean;
  delay?: number;
  className?: string;
}

/**
 * A search box: debounced, a spinner while it searches, a clear button. Esc clears the text; on an empty field it reaches
 * `onKeyDown`, as every other key does, so the field can drive a list below it (a `DataTable` in selection mode, through its handle's `keyDown`).
 */
export function SearchField({ label, value, onSearch, searching = false, delay = 250, className, id, onKeyDown, ...props }: SearchFieldProps) {
  const ownId = useId();
  const inputId = id ?? ownId;
  const input = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState(value);
  const [sent, setSent] = useState(value); // the last query this field reported, or took from outside
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    // the caller taking the query the field just sent must not drop what was typed since
    if (value !== sent) {
      setDraft(value);
      setSent(value);
    }
  }
  const latest = useRef(onSearch);
  useLayoutEffect(() => {
    latest.current = onSearch;
  });
  const settling = draft !== sent;
  useEffect(() => {
    if (!settling) return;
    const timer = setTimeout(() => {
      setSent(draft);
      latest.current(draft);
    }, delay);
    return () => clearTimeout(timer);
  }, [draft, settling, delay]);

  const clear = () => {
    setDraft("");
    if (sent !== "") {
      setSent("");
      onSearch("");
    }
  };
  const keyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Escape" && draft !== "") {
      event.preventDefault();
      event.stopPropagation(); // a dialog around the field must not close on it
      clear();
      return;
    }
    onKeyDown?.(event);
  };
  const busy = searching || settling;
  return (
    <div className={cn("relative min-w-0", className)}>
      <label className="sr-only" htmlFor={inputId}>
        {label}
      </label>
      <span className="pointer-events-none absolute top-1/2 left-3 flex -translate-y-1/2">
        {busy ? <Spinner label="Searching…" size="sm" /> : <Search aria-hidden="true" className="size-3.5 text-muted-foreground" />}
      </span>
      <TextInput
        ref={input}
        id={inputId}
        type="search"
        autoComplete="off"
        spellCheck={false}
        aria-busy={busy}
        {...props}
        value={draft}
        onChange={(event) => setDraft(event.target.value)}
        onKeyDown={keyDown}
        className="pr-9 pl-8 [&::-webkit-search-cancel-button]:appearance-none"
      />
      {draft !== "" ? (
        <button
          type="button"
          aria-label="Clear the search"
          onClick={() => {
            clear();
            input.current?.focus();
          }}
          className="absolute top-1/2 right-1.5 grid size-6 -translate-y-1/2 place-items-center rounded-sm text-muted-foreground transition-colors hover:bg-raised hover:text-foreground"
        >
          <X aria-hidden="true" className="size-3.5" />
        </button>
      ) : null}
    </div>
  );
}
