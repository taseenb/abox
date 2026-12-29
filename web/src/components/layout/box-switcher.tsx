import { Check, ChevronDown, Unplug } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { Code } from "@/components/ui/code";
import { boxesInOrder, switchUrl, useBox } from "@/lib/box";
import { cn } from "@/lib/cn";
import { Link } from "@/lib/router";

export function BoxMark({ className }: { className?: string }) {
  return (
    <span aria-hidden="true" className={cn("grid size-4 shrink-0 place-items-center rounded-sm border border-edge", className)}>
      <span className="size-1.5 rounded-xs bg-foreground" />
    </span>
  );
}

/** Without the switch service (`abox web --detach`) the switcher names the commands that open each box. */
export function BoxSwitcher() {
  const box = useBox();
  const [open, setOpen] = useState(false);
  const panel = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const others = box.boxes.filter((entry) => entry.name !== box.box);
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      button.current?.focus();
    };
    const onPointer = (event: PointerEvent) => {
      if (event.target instanceof Node && !panel.current?.contains(event.target) && !button.current?.contains(event.target)) setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    window.addEventListener("pointerdown", onPointer);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("pointerdown", onPointer);
    };
  }, [open]);
  if (box.name === null) return null;
  const label = (
    <>
      {/* below md the header's badge stands beside it: the name keeps the room */}
      <BoxMark className="max-md:hidden" />
      <span className="truncate font-mono text-meta font-medium">{box.name}</span>
    </>
  );
  if (others.length === 0) {
    return (
      <span className="flex min-w-0 shrink items-center gap-2 text-body" title="The box this page shows">
        {label}
      </span>
    );
  }
  return (
    <div className="relative min-w-0 shrink">
      <button
        ref={button}
        type="button"
        className="flex h-8 min-w-0 items-center gap-2 rounded-lg px-2 transition-colors hover:bg-raised"
        aria-expanded={open}
        aria-controls="box-switcher"
        aria-label={`Box: ${box.name}. Switch to another box`}
        onClick={() => setOpen((value) => !value)}
      >
        {label}
        <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
      </button>
      {open ? (
        <div id="box-switcher" ref={panel} className="absolute top-10 left-0 z-30 w-72 space-y-1 rounded-xl border bg-card p-1 text-meta text-card-foreground shadow-xl shadow-black/10 dark:shadow-black/40">
          <ul aria-label="Boxes" className="space-y-1">
            {boxesInOrder(box).map(({ name, state, current }) => {
              const inner = (
                <>
                  <BoxMark />
                  <span className="flex-1 truncate font-mono">{name}</span>
                  {current ? <Check aria-hidden="true" className="size-4" /> : null}
                  {state === "off" ? (
                    <span title="Disconnected">
                      <Unplug aria-hidden="true" className="size-4" />
                      <span className="sr-only">Disconnected</span>
                    </span>
                  ) : null}
                </>
              );
              return (
                <li key={name}>
                  {current ? (
                    <span aria-current="true" className="flex h-8 items-center gap-2 rounded-lg bg-raised px-2 font-medium">
                      {inner}
                    </span>
                  ) : box.switch !== null ? (
                    <a href={switchUrl(box.switch, "switch", name)} className={cn("flex h-8 items-center gap-2 rounded-lg px-2 hover:bg-raised", state === "off" && "text-muted-foreground")}>
                      {inner}
                    </a>
                  ) : (
                    <span className="flex h-8 items-center gap-2 px-2 text-muted-foreground">{inner}</span>
                  )}
                </li>
              );
            })}
          </ul>
          <p className="border-t px-2 pt-2 pb-1 text-label text-muted-foreground [&_code]:text-foreground">
            {box.switch !== null ? (
              <>abox web opens a tunnel to the box and logs you in. If it needs the box's sudo password, it asks for it in the terminal where abox web runs.</>
            ) : (
              <>
                To open another box, run <Code>abox -b NAME web</Code> on your computer.
              </>
            )}
          </p>
          <Link to="/config/boxes" onClick={() => setOpen(false)} className="flex h-8 items-center rounded-lg px-2 hover:bg-raised">
            Manage boxes
          </Link>
        </div>
      ) : null}
    </div>
  );
}
