/** A missing value is a dash, never "null" or "NaN". */

const DASH = "—";

/** An `Intl` formatter per (kind, locale, options): constructing one costs 10-50 times a use, and tables call these per cell. */
const formatters = new Map<string, unknown>();
function intl<T>(kind: string, locale: string | undefined, options: object, make: () => T): T {
  const key = `${kind}|${locale ?? ""}|${JSON.stringify(options)}`;
  let formatter = formatters.get(key) as T | undefined;
  if (formatter === undefined) {
    formatter = make();
    formatters.set(key, formatter);
  }
  return formatter;
}
const numberFormat = (locale: string | undefined, options: Intl.NumberFormatOptions): Intl.NumberFormat => intl("n", locale, options, () => new Intl.NumberFormat(locale, options));
const dateFormat = (locale: string | undefined, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat => intl("d", locale, options, () => new Intl.DateTimeFormat(locale, options));

export const toMs = (value: string | number | Date | null | undefined): number | null => {
  if (value === null || value === undefined) return null;
  const ms = value instanceof Date ? value.getTime() : typeof value === "number" ? value : Date.parse(value);
  return Number.isFinite(ms) ? ms : null;
};

const UNITS: Array<[Intl.RelativeTimeFormatUnit, number]> = [
  ["second", 60],
  ["minute", 60],
  ["hour", 24],
  ["day", 30],
  ["month", 12],
  ["year", Infinity],
];

export function relativeTime(then: string | number | Date | null | undefined, now: number, locale?: string): string {
  const ms = toMs(then);
  if (ms === null) return "unknown";
  let value = Math.round((ms - now) / 1000);
  if (Math.abs(value) < 5) return "now";
  const rtf = intl("r", locale, {}, () => new Intl.RelativeTimeFormat(locale, { numeric: "auto", style: "short" }));
  for (const [unit, size] of UNITS) {
    if (Math.abs(value) < size) return rtf.format(value, unit);
    value = Math.round(value / size);
  }
  return DASH;
}

export function formatUsd(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return DASH;
  const small = value > 0 && value < 0.01;
  return numberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: small ? 4 : 2, maximumFractionDigits: small ? 4 : 2 }).format(value);
}

export function formatDuration(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return DASH;
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} m ${String(s % 60).padStart(2, "0")} s`;
  return `${Math.floor(s / 3600)} h ${String(Math.floor((s % 3600) / 60)).padStart(2, "0")} m`;
}

/** Bytes by 1024: the unit of the `trail_max_mb` setting. */
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes)) return DASH;
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i += 1;
  }
  return `${value.toFixed(1)} ${units[i]}`;
}

export function formatCount(value: number | null | undefined, locale?: string): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return DASH;
  return numberFormat(locale ?? "en-US", { notation: "compact", maximumFractionDigits: value >= 1_000_000 ? 1 : 0 }).format(value);
}

export function absoluteTime(value: string | number | Date | null | undefined, locale?: string): string {
  const ms = toMs(value);
  if (ms === null) return "unknown";
  return dateFormat(locale, { dateStyle: "medium", timeStyle: "medium" }).format(ms);
}

/** Only UTC and GMT abbreviations are read with certainty (a browser cannot place "CET"): else the box's text. */
export function parseSystemdTime(text: string): string | null {
  const match = /^(?:[A-Za-z]{3} )?(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2})(?:\.\d+)? (?:UTC|GMT)$/.exec(text.trim());
  if (match !== null) return `${match[1]}T${match[2]}Z`;
  return /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(text) && Number.isFinite(Date.parse(text)) ? text : null;
}

export function parseDay(day: string): number | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day)) return null;
  const ms = Date.parse(`${day}T00:00:00Z`);
  // V8 reads 2026-02-31 as March 3: a day that is not on the calendar is not a day
  return Number.isFinite(ms) && new Date(ms).toISOString().startsWith(day) ? ms : null;
}

export function formatDay(day: string, locale?: string): string {
  const ms = parseDay(day);
  return ms === null ? day : dateFormat(locale, { month: "short", day: "numeric", timeZone: "UTC" }).format(ms);
}

export function formatOffset(then: string, start: string): string {
  const a = toMs(then);
  const b = toMs(start);
  if (a === null || b === null) return DASH;
  return `+${formatDuration(Math.max(0, Math.round((a - b) / 1000)))}`;
}

export function formatInt(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return DASH;
  return numberFormat("en-US", {}).format(value);
}

export const plural = (count: number, noun: string, many = `${noun}s`): string => `${formatInt(count)} ${count === 1 ? noun : many}`;

export const ellipsize = (text: string, max: number): string => (text.length > max ? `${text.slice(0, max)}…` : text);

/** A change id where the page shows a bare `#N`: `acme/api#12` in `acme/api` is `#12`, else the id as it is. */
export const shortChange = (change: string, repo: string): string => (change.startsWith(`${repo}#`) ? change.slice(repo.length) : change);
