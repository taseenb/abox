import { useMemo } from "react";

import { wave } from "@brand/gen/wave.ts";

import { cn } from "@/lib/cn";
import { useMotion } from "@/lib/motion";

/**
 * A signal line (`Wave`): a series of values drawn as steps (the runs in flight beside the daemon's state, a stat
 * card's trend), or with no values a line from its seed. The line never moves; with `live` (and motion on) its last point, a 3 px
 * dot, breathes. `label`: the line says something (an image with that name), `color`: a series' own colour for `edge`.
 */
export function Wave({ values, seed = "heartbeat", width, height, live = false, label, color, className }: { values?: readonly number[]; seed?: string; width: number; height: number; live?: boolean; label?: string; color?: string; className?: string }) {
  const { on } = useMotion();
  const w = useMemo(() => wave(values !== undefined ? { width, height, values } : { width, height, seed }), [values, seed, width, height]);
  const named = label !== undefined ? { role: "img", "aria-label": label } : { "aria-hidden": true };
  return (
    <svg {...named} viewBox={`0 0 ${width} ${height}`} width={width} height={height} className={cn("shrink-0 overflow-visible", className)}>
      {label !== undefined ? <title>{label}</title> : null}
      <path d={w.d} className="fill-none stroke-edge" style={color !== undefined ? { stroke: color } : undefined} strokeWidth={1.5} strokeLinejoin="round" strokeLinecap="round" />
      <circle
        cx={w.last[0]}
        cy={w.last[1]}
        r={1.5}
        className={cn(live ? "fill-ring" : "fill-edge", live && on && "origin-center animate-breath [transform-box:fill-box]")}
        style={color !== undefined && !live ? { fill: color } : undefined}
      />
    </svg>
  );
}
