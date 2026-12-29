import { ChevronDown } from "lucide-react";
import { useState, type ComponentProps, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from "react";

import { cn } from "@/lib/cn";


const CONTROL =
  "h-9 w-full rounded-lg border border-input bg-card px-3 text-meta shadow-xs transition-[border-color,box-shadow] duration-150 placeholder:text-muted-foreground hover:border-foreground/45 disabled:opacity-50";

export function Field({ label, htmlFor, className, children }: { label: string; htmlFor: string; className?: string; children: ReactNode }) {
  return (
    <div className={cn("flex min-w-0 flex-col gap-1", className)}>
      <label htmlFor={htmlFor} className="text-label text-muted-foreground">
        {label}
      </label>
      {children}
    </div>
  );
}

export function NativeSelect({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <div className="relative min-w-0">
      <select className={cn(CONTROL, "appearance-none pr-8", className)} {...props} />
      <ChevronDown aria-hidden="true" className="pointer-events-none absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
    </div>
  );
}

export function TextInput({ className, ...props }: ComponentProps<"input">) {
  return <input className={cn(CONTROL, className)} {...props} />;
}

/** A value not in the list (a pasted link) is still shown as the current choice, not as "any". */
export function OptionSelect({
  anyLabel,
  options,
  value,
  ...props
}: { anyLabel: string; options: ReadonlyArray<readonly [string, string]>; value: string } & Omit<SelectHTMLAttributes<HTMLSelectElement>, "value" | "children">) {
  return (
    <NativeSelect value={value} {...props}>
      <option value="">{anyLabel}</option>
      {value !== "" && !options.some(([option]) => option === value) ? <option value={value}>{value}</option> : null}
      {options.map(([option, label]) => (
        <option key={option} value={option}>
          {label}
        </option>
      ))}
    </NativeSelect>
  );
}

/** Takes the URL's value again when it changes (back/forward, "Clear"); not remounted, so the caret and focus stay. */
export function SyncedInput({ value, ...props }: { value: string } & Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "defaultValue" | "onChange">) {
  const [draft, setDraft] = useState(value);
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    setDraft(value);
  }
  return <TextInput {...props} value={draft} onChange={(event) => setDraft(event.target.value)} />;
}

/** A multi-line field: the same edge, ground and focus as a single-line one; `mono` for code and configuration. */
export function Textarea({ className, mono = false, ...props }: { mono?: boolean } & ComponentProps<"textarea">) {
  return <textarea className={cn(CONTROL, "h-auto min-h-24 py-2 leading-relaxed read-only:bg-muted", mono && "font-mono text-label", className)} {...props} />;
}
