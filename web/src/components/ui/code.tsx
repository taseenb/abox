import type { ComponentProps, HTMLAttributes } from "react";

import { cn } from "@/lib/cn";

export function Code({ className, ...props }: HTMLAttributes<HTMLElement>) {
  return <code className={cn("rounded-sm bg-muted px-1.5 py-0.5 font-mono text-[0.85em] break-words text-foreground", className)} {...props} />;
}

/**
 * A bordered block of code, a panel (4 px) on code's one ground, the raised; a call site adds its height and wrap. One
 * that `scrolls` (a height of its caller's) is a region named by its label that takes the keyboard's focus, as LogPane
 * is, so its lines scroll from the keyboard.
 */
export function CodeBlock({ className, scrolls, ...props }: HTMLAttributes<HTMLPreElement> & ({ scrolls?: false } | { scrolls: true; "aria-label": string })) {
  const region = scrolls === true ? ({ role: "region", tabIndex: 0 } as const) : {};
  return <pre {...region} className={cn("overflow-x-auto rounded-xl border bg-muted p-3 font-mono text-label leading-relaxed text-foreground", className)} {...props} />;
}

/**
 * A log's lines: a bordered pane in code's face, as tall as the window allows, that scrolls; `ref` and `onScroll` pass
 * through. It is a region named by its caller that takes the keyboard's focus, so its lines scroll from the keyboard
 * where nothing in them does.
 */
export function LogPane({ className, ...props }: ComponentProps<"div"> & { "aria-label": string }) {
  return (
    <div
      role="region"
      tabIndex={0}
      className={cn("kit-bordered h-pane min-h-64 overflow-auto py-1 font-mono text-label leading-relaxed", className)}
      {...props}
    />
  );
}

/** A list of paths, keys or lines in code's face: a plan's files, what a purge deletes, an op's values. */
export function PathList({ className, ...props }: ComponentProps<"ul">) {
  return <ul className={cn("font-mono text-label text-foreground", className)} {...props} />;
}
