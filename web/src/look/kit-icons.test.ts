import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import { ICONS, OUT, render } from "../../scripts/kit-icons.mjs";

import { KIND_ICONS } from "@/lib/icons";
import { TONE_NAMES, TONES } from "@/lib/tones";

/** `public/kit/icons.css` is generated (scripts/kit-icons.mjs): the extensions' pages get the UI's own icons. */

const kebab = (pascal: string): string => pascal.replace(/([a-z0-9])([A-Z])/g, "$1-$2").replace(/([A-Za-z])([0-9])/g, "$1-$2").toLowerCase();
const nameOf = (icon: { displayName?: string }): string => kebab(icon.displayName ?? "");
const table = ICONS as Record<string, string>;

describe("the page kit's icons", () => {
  it("are what the generator makes now", () => {
    expect(readFileSync(OUT, "utf8")).toBe(render());
  });

  it("are the UI's icons, for every kind and every state", () => {
    for (const [kind, icon] of Object.entries(KIND_ICONS)) expect([kind, table[kind]]).toEqual([kind, nameOf(icon)]);
    for (const tone of TONE_NAMES) expect([tone, table[tone]]).toEqual([tone, nameOf(TONES[tone].icon)]);
  });
});
