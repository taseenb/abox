
export interface Axis {
  max: number;
  ticks: number[];
}

const clean = (value: number): number => Number(value.toPrecision(12));
const MAX_INTERVALS = 4;

/** At most 4 intervals, each 1, 2 or 5 times a power of ten. Counts (`integer`) never get a step under 1. */
export function niceAxis(top: number, options: { integer?: boolean } = {}): Axis {
  const data = Number.isFinite(top) && top > 0 ? top : 0;
  const raw = data === 0 ? 1 : data / MAX_INTERVALS;
  const base = 10 ** Math.floor(Math.log10(raw));
  const fraction = raw / base;
  let step = clean((fraction <= 1 + 1e-9 ? 1 : fraction <= 2 + 1e-9 ? 2 : fraction <= 5 + 1e-9 ? 5 : 10) * base);
  if (options.integer === true) step = Math.max(1, step);
  const intervals = Math.max(1, Math.ceil(clean(data / step)));
  return { max: clean(intervals * step), ticks: Array.from({ length: intervals + 1 }, (_, i) => clean(step * i)) };
}

export interface Point {
  x: number;
  y: number;
}

export function linePath(points: ReadonlyArray<Point | null>): string {
  let path = "";
  let pen = false;
  for (const point of points) {
    if (point === null) {
      pen = false;
      continue;
    }
    path += `${path === "" ? "" : " "}${pen ? "L" : "M"}${point.x},${point.y}`;
    pen = true;
  }
  return path;
}
