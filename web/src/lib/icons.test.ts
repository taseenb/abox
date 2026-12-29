import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { KIND_ICONS } from "./icons";

/** No figure and no metaphor: an agent has no face, a role is no person. */
describe("the kinds' icons", () => {
  const source = readFileSync(join(import.meta.dirname, "icons.ts"), "utf8");

  it("import no robot, brain, sparkle or footprint", () => {
    for (const name of ["Bot", "Brain", "BrainCircuit", "Sparkles", "Footprints"]) expect(source).not.toMatch(new RegExp(`\\b${name},`));
  });

  it("draw neither an agent nor a role as a person", () => {
    for (const kind of ["agent", "role"] as const) expect([kind, KIND_ICONS[kind].displayName ?? ""]).not.toEqual([kind, expect.stringMatching(/^User/)]);
  });
});
