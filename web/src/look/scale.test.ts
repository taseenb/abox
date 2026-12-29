import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

import { cn } from "@/lib/cn";

/**
 * The grid holds only if it is enforced: the views and the components outside the kit use the scale
 * (look/scale.css, Tailwind's 4 px spacing), never an arbitrary value such as `text-[13px]`, `gap-[6px]` or
 * `grid-cols-[...]`, and a spacing utility (gap, padding, margin, space-x/y, negative or behind a variant) takes only
 * the scale's steps: 0, 1, 2, 3, 4, 6, 8, 12, 16 (4 to 64 px), never one between them (`gap-1.5`, `p-5`, `-my-0.5`,
 * `px-px`). The kit (components/ui) and the drawings (components/look, components/charts) may.
 */

const SRC = join(import.meta.dirname, "..");
/** Tailwind's sizes between the scale's steps (18, 30 px …) or above it: the scale has label to page, nothing else. */
const OFF_SCALE = /(?<![\w-])text-(?:base|lg|xl|[2-9]xl)(?![\w-])/g;
const ARBITRARY = /(?<![\w-])-?(?:text|gap|gap-x|gap-y|grid-cols|grid-rows|p|px|py|pt|pb|pl|pr|ps|pe|m|mx|my|mt|mb|ml|mr|space-y|space-x|size|w|h|min-w|max-w|min-h|max-h|tracking|leading|rounded|top|left|right|bottom|inset|translate-x|translate-y)-\[[^\]\s]+\]/g;
/** A spacing utility and its step (`md:-my-0.5` gives `0.5`); `auto` and arbitrary values are not steps. */
const SPACING = /(?<![\w-])-?(?:gap|gap-x|gap-y|p|px|py|pt|pb|pl|pr|ps|pe|m|mx|my|mt|mb|ml|mr|ms|me|space-x|space-y)-(px|\d+(?:\.\d+)?)(?![\w.-])/g;
const STEPS = new Set(["0", "1", "2", "3", "4", "6", "8", "12", "16"]);
const KIT = ["components/ui/", "components/look/", "components/charts/"];

function sources(dir: string): string[] {
  return readdirSync(join(SRC, dir), { withFileTypes: true, recursive: true })
    .filter((entry) => entry.isFile() && /\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name))
    .map((entry) => relative(SRC, join(entry.parentPath, entry.name)));
}

const files = [...sources("views"), ...sources("components")].filter((file) => !KIT.some((kit) => file.startsWith(kit)));
const arbitrary = (file: string): string[] => readFileSync(join(SRC, file), "utf8").match(ARBITRARY) ?? [];

describe("the scale", () => {
  it("is used outside the kit: no arbitrary value", () => {
    const found = files.flatMap((file) => arbitrary(file).map((value) => `${file}: ${value}`));
    expect(found).toEqual([]);
  });

  it("is the only type scale outside the kit: no size between its steps", () => {
    const found = files.flatMap((file) => (readFileSync(join(SRC, file), "utf8").match(OFF_SCALE) ?? []).map((value) => `${file}: ${value}`));
    expect(found).toEqual([]);
  });

  it("spaces outside the kit: only its steps", () => {
    const found = files.flatMap((file) =>
      [...readFileSync(join(SRC, file), "utf8").matchAll(SPACING)].filter((match) => !STEPS.has(match[1] ?? "")).map((match) => `${file}: ${match[0]}`),
    );
    expect(found).toEqual([]);
  });

  it("has one name per size, the kit included: never Tailwind's text-xs, text-sm or text-base", () => {
    const all = [...sources("views"), ...sources("components"), ...sources("lib")];
    const found = all.flatMap((file) => (readFileSync(join(SRC, file), "utf8").match(/(?<![\w-])text-(?:xs|sm|base)(?![\w-])/g) ?? []).map((value) => `${file}: ${value}`));
    expect(found).toEqual([]);
  });

  it("sizes the kit's text on the scale: no arbitrary size in components/ui but inline code's, relative to its text", () => {
    const found = sources("components/ui").flatMap((file) => (readFileSync(join(SRC, file), "utf8").match(/(?<![\w-])text-\[(?![\d.]+em\])[^\]\s]+\]/g) ?? []).map((value) => `${file}: ${value}`));
    expect(found).toEqual([]);
  });

  it("is known to the class merger: a colour keeps the size", () => {
    expect(cn("text-meta", "text-muted-foreground")).toBe("text-meta text-muted-foreground");
    expect(cn("text-meta", "text-body")).toBe("text-body");
  });
});
