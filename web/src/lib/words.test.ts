import { describe, expect, it } from "vitest";

import { harnessName } from "./words";

/** A harness is said by its extension's name; with no name to say, by its id. */
describe("harnessName", () => {
  it("says the extension's name", () => {
    expect(harnessName("opencode", new Map([["opencode", "OpenCode"]]))).toBe("OpenCode");
  });

  it("says the id of a harness the list does not name", () => {
    expect(harnessName("opencode", new Map())).toBe("opencode");
  });

  it("says the id for an empty name, as for none", () => {
    expect(harnessName("opencode", new Map([["opencode", ""]]))).toBe("opencode");
  });
});
