import { cn } from "@/lib/cn";

/** Work in flight: a cell that comes on and goes off; it stays on when motion is off. */
export function Cell({ size = 16, className }: { size?: number; className?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 16 16" width={size} height={size} className={cn("shrink-0", className)}>
      <rect x={3.5} y={3.5} width={9} height={9} rx={1} className="fill-none stroke-current" strokeOpacity={0.4} />
      <rect x={5} y={5} width={6} height={6} rx={0.5} className="animate-cell fill-current" />
    </svg>
  );
}

const STATIONS = [0, 1, 2, 3];
const [WIDTH, HEIGHT, SIDE] = [192, 40, 38];

/** A lane with nothing in it, from above: its four stations and the door in the wall. */
export function DarkLane({ className }: { className?: string }) {
  return (
    <svg aria-hidden="true" viewBox={`0 0 ${WIDTH} ${HEIGHT}`} width={WIDTH} height={HEIGHT} className={cn("fill-none stroke-edge", className)}>
      <rect x={0.5} y={0.5} width={WIDTH - 1} height={HEIGHT - 1} rx={2} />
      <g className="stroke-line">
        {STATIONS.map((n) => (
          <path key={n} d={`M${(n + 1) * SIDE + 4.5} 1V${HEIGHT - 1}`} />
        ))}
        <rect x={WIDTH - 24.5} y={10.5} width={12} height={HEIGHT - 21} rx={1} />
      </g>
    </svg>
  );
}
