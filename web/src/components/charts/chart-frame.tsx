import { useEffect, useRef, useState, type ReactNode } from "react";

import { niceAxis } from "./scale";


export interface ChartSeries {
  name: string;
  values: number[];
  color: string;
}

/** `integer`: the values are counts, so whole numbers only on the axis. */
export interface ChartProps {
  labels: string[];
  series: ChartSeries[];
  height?: number;
  integer?: boolean;
  formatValue?: (value: number) => string;
  ariaLabel: string;
}

export const plainValue = (value: number): string => String(value);

export interface Geometry {
  left: number;
  top: number;
  plotW: number;
  plotH: number;
  band: number;
  y: (value: number) => number;
  /** The days drawn: all of them, or on a narrow card the last NARROW_DAYS (the table under the chart has all). */
  labels: string[];
  series: ChartSeries[];
}

/**
 * The chart is drawn at its card's pixel width, so its text is the scale's 12 px. On a card under NARROW it draws the
 * last NARROW_DAYS, and the table under it has them all.
 */
const WIDTH = 640;
const NARROW = 480;
const NARROW_DAYS = 7;
const FONT = 12;
const LABEL_W = 52;
const MARGIN = { left: 52, right: 8, top: 8, bottom: 22 };

function useChartWidth() {
  const box = useRef<HTMLDivElement>(null);
  const [measured, setMeasured] = useState(WIDTH);
  useEffect(() => {
    const el = box.current;
    if (el === null || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      const w = Math.round(entry?.contentRect.width ?? 0);
      if (w > 0) setMeasured(w);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return { box, width: measured };
}

export function ChartFrame({
  labels: all,
  top,
  integer = false,
  height,
  formatValue,
  ariaLabel,
  series: allSeries,
  children,
}: {
  labels: string[];
  top: number;
  integer?: boolean;
  height: number;
  formatValue: (value: number) => string;
  ariaLabel: string;
  series: ChartSeries[];
  children: (geometry: Geometry) => ReactNode;
}) {
  const { box, width } = useChartWidth();
  const from = width < NARROW ? Math.max(0, all.length - NARROW_DAYS) : 0;
  const labels = all.slice(from);
  const series = from === 0 ? allSeries : allSeries.map((s) => ({ ...s, values: s.values.slice(from) }));
  const plotW = width - MARGIN.left - MARGIN.right;
  const plotH = height - MARGIN.top - MARGIN.bottom;
  const band = labels.length === 0 ? plotW : plotW / labels.length;
  const axis = niceAxis(top, { integer });
  const y = (value: number) => MARGIN.top + plotH - (Math.max(0, Math.min(axis.max, value)) / axis.max) * plotH;
  // at most 7 day labels, each with room for its text (LABEL_W px at the 12 px font)
  const step = Math.max(1, Math.ceil(labels.length / 7), Math.ceil((labels.length * LABEL_W) / plotW));
  return (
    <figure className="m-0">
      <div ref={box} className="overflow-x-auto">
        <svg role="img" aria-label={ariaLabel} viewBox={`0 0 ${width} ${height}`} width={width} height={height} className="block">
          <title>{ariaLabel}</title>
          {axis.ticks.map((tick) => (
            <g key={tick}>
              <line x1={MARGIN.left} x2={width - MARGIN.right} y1={y(tick)} y2={y(tick)} stroke="currentColor" strokeOpacity={tick === 0 ? 0.35 : 0.12} />
              <text x={MARGIN.left - 6} y={y(tick)} textAnchor="end" dominantBaseline="middle" fontSize={FONT} className="fill-muted-foreground">
                {formatValue(tick)}
              </text>
            </g>
          ))}
          {labels.map((label, i) =>
            i % step === 0 ? (
              <text key={`${label}-${i}`} x={MARGIN.left + band * (i + 0.5)} y={height - 6} textAnchor="middle" fontSize={FONT} className="fill-muted-foreground">
                {label}
              </text>
            ) : null,
          )}
          {children({ left: MARGIN.left, top: MARGIN.top, plotW, plotH, band, y, labels, series })}
        </svg>
      </div>
      {allSeries.length > 1 ? (
        <figcaption>
          <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-label text-muted-foreground">
            {allSeries.map((s) => (
              <li key={s.name} className="flex items-center gap-1.5">
                <span aria-hidden="true" className="inline-block size-2.5 rounded-sm" style={{ backgroundColor: s.color }} />
                {s.name}
              </li>
            ))}
          </ul>
        </figcaption>
      ) : null}
      <details className="mt-2 text-label text-muted-foreground">
        <summary className="cursor-pointer">Show the numbers as a table</summary>
        <div className="mt-2 max-h-64 overflow-auto rounded-xl border">
          <table className="w-full text-left tabular-nums">
            <caption className="sr-only">{ariaLabel}</caption>
            <thead className="bg-muted/50">
              <tr>
                <th scope="col" className="px-2 py-1 font-medium">
                  <span className="sr-only">Label</span>
                </th>
                {allSeries.map((s) => (
                  <th key={s.name} scope="col" className="px-2 py-1 text-right font-medium">
                    {s.name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y">
              {all.map((label, i) => (
                <tr key={`${label}-${i}`}>
                  <th scope="row" className="px-2 py-1 font-normal whitespace-nowrap">
                    {label}
                  </th>
                  {allSeries.map((s) => (
                    <td key={s.name} className="px-2 py-1 text-right tabular-nums">
                      {formatValue(s.values[i] ?? 0)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  );
}
