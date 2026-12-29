import type { AgentRole } from "@/look/tokens";
import { cn } from "@/lib/cn";

/** An agent's square beside a name, a solid of the figures: its neon in both themes, in a hairline of its colour (a spare has no neon). */
export function AgentSquare({ role, active = false, dim = false, className }: { role: AgentRole; active?: boolean; dim?: boolean; className?: string }) {
  const colour = `var(--agent-${role})`;
  const neon = `var(--neon-${role}, ${colour})`;
  return (
    <span aria-hidden="true" className={cn("relative inline-grid size-2.5 shrink-0 place-items-center", className)}>
      {active ? <span className="absolute inset-[-2px] animate-breath rounded-(--brand-radius-cell) opacity-30 blur-[2px]" style={{ backgroundColor: neon }} /> : null}
      <span className={cn("relative size-full rounded-(--brand-radius-cell) border", dim && "opacity-35")} style={{ backgroundColor: neon, borderColor: colour }} />
    </span>
  );
}
