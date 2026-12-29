import { ChartFrame, plainValue, type ChartProps } from "./chart-frame";

export interface BarSeriesProps extends ChartProps {
  stacked?: boolean;
}

/** The thickest a bar gets (viewBox units): a few days on a wide chart must not be slabs. */
const BAR_MAX = 24;
const GAP = 2;
const RADIUS = 4;

function barPath(x: number, y: number, width: number, height: number, round: boolean): string {
  const r = round ? Math.min(RADIUS, width / 2, height) : 0;
  if (r <= 0) return `M${x},${y + height}V${y}H${x + width}V${y + height}Z`;
  return `M${x},${y + height}V${y + r}Q${x},${y} ${x + r},${y}H${x + width - r}Q${x + width},${y} ${x + width},${y + r}V${y + height}Z`;
}

/** Every bar has a native `<title>` tooltip, and the numbers are in a table under the chart: no value is hover-only. */
export function BarSeries({ labels, series, stacked = false, height = 180, integer = false, formatValue = plainValue, ariaLabel }: BarSeriesProps) {
  const totals = labels.map((_, i) => series.reduce((sum, s) => sum + (s.values[i] ?? 0), 0));
  const top = stacked ? Math.max(0, ...totals) : Math.max(0, ...series.flatMap((s) => s.values));
  return (
    <ChartFrame labels={labels} top={top} integer={integer} height={height} formatValue={formatValue} ariaLabel={ariaLabel} series={series}>
      {({ left, band, y, labels, series }) => {
        const barW = Math.min(BAR_MAX, stacked ? band * 0.7 : (band * 0.8) / Math.max(1, series.length));
        return labels.map((label, i) => {
          const slot = left + band * i;
          const lastVisible = stacked ? series.reduce((found, s, k) => ((s.values[i] ?? 0) > 0 ? k : found), -1) : -1;
          let base = 0;
          return (
            <g key={`${label}-${i}`}>
              {series.map((s, k) => {
                const value = Math.max(0, s.values[i] ?? 0);
                const x = stacked ? slot + (band - barW) / 2 : slot + (band - barW * series.length) / 2 + barW * k;
                const from = base;
                if (stacked) base += value;
                const yTop = y((stacked ? from : 0) + value);
                // 2 units of air, never at the cost of the whole mark
                const gap = stacked && from > 0 && y(from) - yTop > GAP * 2 ? GAP : 0;
                const height = y(stacked ? from : 0) - yTop - gap;
                const width = stacked || k === series.length - 1 ? barW : barW - GAP;
                return (
                  <path key={s.name} data-bar="" data-y={yTop} data-height={height} d={height <= 0 ? "" : barPath(x, yTop, width, height, stacked ? k === lastVisible : true)} fill={s.color}>
                    <title>{`${label}: ${s.name} ${formatValue(value)}`}</title>
                  </path>
                );
              })}
            </g>
          );
        });
      }}
    </ChartFrame>
  );
}
