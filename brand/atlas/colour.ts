// The colours a scene is painted in, from the brand's tokens: the agents' and the three of a state. The neon of an agent is
// its colour in the dark theme and the solid's colour in both; in the light theme a line or a word takes the agent's deeper
// colour. Pure.
import { clamp } from "./math.ts";
import type { Tone } from "./draw.ts";

export type RGB = readonly [number, number, number];

const encode = (linear: number): number => {
  const x = clamp(linear);
  return x <= 0.0031308 ? 12.92 * x : 1.055 * x ** (1 / 2.4) - 0.055;
};

/**
 * `oklch(L C h)`, `lab(L a b)` (percentages too), `#rgb`, `#rrggbb` or `rgb(r g b)`, as red, green and blue, 0 … 1. The
 * tokens are in oklch, and a site's build may write them as lab. Any other form is an error, not a wrong colour.
 */
export function rgbOf(text: string): RGB {
  const value = text.trim();
  if (value.startsWith("#")) {
    const long = value.length === 4 ? [1, 2, 3].map((i) => value.charAt(i).repeat(2)) : [1, 3, 5].map((i) => value.slice(i, i + 2));
    return long.map((part) => parseInt(part, 16) / 255) as unknown as RGB;
  }
  const parts = (/\(([^)]*)\)/.exec(value)?.[1] ?? "").split(/[\s,/]+/).filter(Boolean);
  const number = (index: number, whole: number): number => {
    const part = parts[index] ?? "0";
    return part.endsWith("%") ? (parseFloat(part) / 100) * whole : parseFloat(part) || 0;
  };
  if (value.startsWith("lab")) {
    const y = (number(0, 100) + 16) / 116;
    const linear = (f: number): number => (f > 6 / 29 ? f ** 3 : (f - 4 / 29) * 3 * (6 / 29) ** 2);
    const [X, Y, Z] = [0.96422 * linear(y + number(1, 125) / 500), linear(y), 0.82521 * linear(y - number(2, 125) / 200)];
    return [encode(3.1338561 * X - 1.6168667 * Y - 0.4906146 * Z), encode(-0.9787684 * X + 1.9161415 * Y + 0.033454 * Z), encode(0.0719453 * X - 0.2289914 * Y + 1.4052427 * Z)];
  }
  if (value !== "" && !/^(rgba?|oklch)\(/.test(value)) throw new Error(`a colour in a form that the drawings do not read: ${value}`);
  if (!value.startsWith("oklch")) return [number(0, 255) / 255, number(1, 255) / 255, number(2, 255) / 255];
  const [L, C, h] = [number(0, 1), number(1, 0.4), (number(2, 360) * Math.PI) / 180];
  const [a, b] = [C * Math.cos(h), C * Math.sin(h)];
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    encode(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s),
    encode(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s),
    encode(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s),
  ];
}
/** A token, `oklch(L C h)`, as #rrggbb, as look.OKLCH.Hex does in Go (clipped, then rounded). */
export function hexOf(colour: string): string {
  if (!/^oklch\([0-9.]+ [0-9.]+ [0-9.]+\)$/.test(colour)) throw new Error(`not an oklch(L C h) colour: ${colour}`);
  return `#${rgbOf(colour).map((x) => Math.round(x * 255).toString(16).padStart(2, "0")).join("")}`;
}

export type Coloured = Exclude<Tone, "ink">;
export interface Palette {
  dark: boolean;
  bg: RGB;
  ink: RGB;
  /** Each agent's solid, and its lines and words. */
  neon: Record<Coloured, RGB>;
  deep: Record<Coloured, RGB>;
}
const AGENTS: readonly Coloured[] = ["triage", "lead", "builder", "reviewer"];
const STATES: readonly Coloured[] = ["ok", "warn", "error"];

/** The palette of a page, from its variables: `read("--look-ink")`. */
export function paletteOf(read: (name: string) => string): Palette {
  const bg = rgbOf(read("--look-bg"));
  const ink = rgbOf(read("--look-ink"));
  const each = (of: (role: Coloured) => string): Record<Coloured, RGB> => Object.fromEntries([...AGENTS.map((role) => [role, rgbOf(of(role))]), ...STATES.map((state) => [state, rgbOf(read(`--look-${state}`))])]) as Record<Coloured, RGB>;
  const deep = each((role) => read(`--agent-${role}`));
  return { dark: bg[0] + bg[1] + bg[2] < ink[0] + ink[1] + ink[2], bg, ink, neon: each((role) => read(`--neon-${role}`) || read(`--agent-${role}`)), deep };
}

/** The palette of a theme, from `brand/tokens.json`'s look. */
export function paletteOfTokens(look: { themes: Record<string, Record<string, string>>; agents: Record<string, Record<string, string>> }, theme: "dark" | "light"): Palette {
  return paletteOf((name) => {
    const [, kind, key] = /^--(look|agent|neon)-(.+)$/.exec(name) ?? [];
    return (kind === "look" ? look.themes[theme]?.[key ?? ""] : look.agents[key ?? ""]?.[kind === "neon" ? "dark" : theme]) ?? "";
  });
}

const mix = (a: RGB, b: RGB, k: number): RGB => [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k];
const text = (rgb: RGB, alpha = 1): string => {
  const hex = rgb.map((v) => Math.round(clamp(v) * 255));
  return alpha >= 1 ? `#${hex.map((v) => v.toString(16).padStart(2, "0")).join("")}` : `rgba(${hex.join(",")},${+alpha.toFixed(2)})`;
};

/** The page. */
export const baseColour = (p: Palette): string => text(p.bg);

/** A face of a solid: `face` is how much light falls on it (the top 1). */
export function faceColour(p: Palette, tone: Tone, share: number, lit: number, face: number): string {
  if (p.dark) {
    const full = tone === "ink" ? p.ink : mix(p.ink, p.neon[tone], share);
    return text(mix(p.bg, full, lit * face));
  }
  // On white an off cell is nearly the page, and a lit one is dark; a neon keeps its light.
  const ground = mix(p.bg, p.ink, (1 - face) * 0.16);
  const neutral = mix(ground, mix(p.ink, p.bg, (1 - face) * -0.06), clamp(lit * 0.85 - 0.12));
  if (tone === "ink") return text(neutral);
  const neon = mix(ground, mix([0, 0, 0], p.neon[tone], 0.72 + 0.28 * face), Math.min(lit * 1.1, 1));
  return text(mix(neutral, neon, share));
}

/** The hairline round a solid's faces. */
export function hairColour(p: Palette, tone: Tone, share: number, lit: number): string {
  const colour = tone === "ink" ? p.ink : mix(p.ink, p.dark ? p.neon[tone] : p.deep[tone], share);
  return text(colour, (p.dark ? 0.1 : 0.3) + (p.dark ? 0.16 : 0.3) * lit);
}

/** A line, an outline or a wash. */
export function lineColour(p: Palette, tone: Tone, share: number, alpha: number): string {
  if (tone === "ink") return text(p.ink, Math.min(alpha * (p.dark ? 1 : 1.05), 0.99));
  return text(mix(p.ink, p.dark ? p.neon[tone] : p.deep[tone], share), Math.min(alpha * (p.dark ? 1 : 1.25), 0.99));
}
/** A filled area takes the neon in both themes. */
export function washColour(p: Palette, tone: Tone, share: number, alpha: number): string {
  return text(tone === "ink" ? p.ink : mix(p.ink, p.neon[tone], share), Math.min(alpha, 0.99));
}
