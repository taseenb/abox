import { describe, expect, it } from "vitest";

import { startCursor } from "./run-trail";

describe("startCursor", () => {
  it("starts 5 records before the one a link points at (the cursor is the last record not shown)", () => {
    expect(startCursor("8")).toBe("2"); // shows 3, 4, 5, 6, 7, then 8
    expect(startCursor("7")).toBe("1"); // shows 2 to 6, then 7: only record 1 is left out
    expect(startCursor("100")).toBe("94");
  });

  it("is the start of the trail when the record is within the context of it", () => {
    for (const near of ["1", "2", "3", "6"]) expect(startCursor(near)).toBeUndefined();
  });

  it("is the start of the trail for no record, or for a value that is not one", () => {
    for (const junk of ["", "0", "-4", "abc", "1.5", "99999999999"]) expect(startCursor(junk)).toBeUndefined();
  });

  it("never asks for a cursor the server refuses (above 2^31)", () => {
    expect(startCursor("9999999999")).toBe(String(2 ** 31 - 6));
  });
});
