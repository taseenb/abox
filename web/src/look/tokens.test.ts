import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { hex, render } from "../../scripts/tokens.mjs";

import { AGENT_ROLES, MOTION, PALETTE } from "./tokens";

/** `tokens.css` and `tokens.ts` are generated from cli/internal/look/tokens.json: rendering again gives the committed files. */

const here = import.meta.dirname;
const json = readFileSync(join(here, "..", "..", "..", "cli", "internal", "look", "tokens.json"), "utf8");

describe("the generated tokens", () => {
  it("are what the generator makes of tokens.json now", () => {
    const { css, ts } = render(json);
    expect(readFileSync(join(here, "tokens.css"), "utf8")).toBe(css);
    expect(readFileSync(join(here, "tokens.ts"), "utf8")).toBe(ts);
    expect(readFileSync(join(here, "..", "..", "public", "kit", "tokens.css"), "utf8")).toBe(css);
  });

  it("give both themes every neutral, signal and agent colour, and the motion budget", () => {
    for (const theme of ["light", "dark"] as const) {
      for (const key of ["bg", "surface", "raised", "line", "edge", "ink", "muted", "focus", "ok", "warn", "error"] as const) expect(PALETTE[theme][key]).toMatch(/^#[0-9a-f]{6}$/);
      for (const role of AGENT_ROLES) expect(PALETTE[theme][`agent-${role}`]).toMatch(/^#[0-9a-f]{6}$/);
    }
    expect(PALETTE.light.bg).not.toBe(PALETTE.dark.bg);
    expect(MOTION.fps).toBeLessThanOrEqual(30);
    // every duration and the easing are tokens, not numbers in a component
    expect(MOTION).toMatchObject({ enterMs: 240, hoverMs: 120, ease: "cubic-bezier(0.2, 0, 0, 1)" });
    const css = readFileSync(join(here, "tokens.css"), "utf8");
    for (const name of ["breath", "pulse", "enter", "hover", "ease"]) expect(css).toContain(`--motion-${name}: `);
  });
});

describe("the generator", () => {
  const tokens = () => JSON.parse(json) as Record<string, unknown> & { themes: Record<string, Record<string, string>>; agents: Record<string, Record<string, string>>; motion: Record<string, number> };

  it("converts oklch to sRGB hex, clamped to the gamut", () => {
    expect(hex("oklch(0 0 0)")).toBe("#000000");
    expect(hex("oklch(1 0 0)")).toBe("#ffffff");
    expect(hex("oklch(0.628 0.258 29.23)")).toBe("#ff0000");
    expect(hex("oklch(0.9 0.4 140)")).toMatch(/^#[0-9a-f]{6}$/);
  });

  it("refuses a malformed colour, a missing token, another version, a motion budget that is not positive and an ease that is not a curve", () => {
    expect(() => hex("#123456")).toThrow(/not an oklch/);
    const missing = tokens();
    delete missing.themes.dark?.edge;
    expect(() => render(JSON.stringify(missing))).toThrow(/dark edge is missing/);
    const role = tokens();
    delete role.agents.builder?.light;
    expect(() => render(JSON.stringify(role))).toThrow(/agent builder has no light colour/);
    expect(() => render(JSON.stringify({ ...tokens(), v: 2 }))).toThrow(/version 2/);
    expect(() => render(JSON.stringify({ ...tokens(), motion: { ...tokens().motion, pulse_ms: 0 } }))).toThrow(/positive/);
    expect(() => render(JSON.stringify({ ...tokens(), motion: { ...tokens().motion, enter_ms: undefined } }))).toThrow(/positive/);
    expect(() => render(JSON.stringify({ ...tokens(), motion: { ...tokens().motion, ease: "bounce" } }))).toThrow(/ease/);
  });
});
