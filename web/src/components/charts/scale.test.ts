import { describe, expect, it } from "vitest";

import { linePath, niceAxis } from "./scale";

describe("niceAxis", () => {
  it("puts round numbers on the axis, whatever the data", () => {
    expect(niceAxis(8)).toEqual({ max: 8, ticks: [0, 2, 4, 6, 8] }); // not 0, 2.67, 5.33, 8
    expect(niceAxis(5.24)).toEqual({ max: 6, ticks: [0, 2, 4, 6] });
    expect(niceAxis(10_000_000).ticks).toEqual([0, 5_000_000, 10_000_000]);
    expect(niceAxis(0.0066).ticks).toEqual([0, 0.002, 0.004, 0.006, 0.008]);
    expect(niceAxis(100).ticks).toEqual([0, 50, 100]);
  });
  it("never has more than 4 intervals and always covers the data", () => {
    for (const top of [0.3, 1, 1.5, 2, 3, 7, 9.9, 11, 40, 99, 101, 999, 12345, 4_800_000]) {
      const axis = niceAxis(top);
      expect(axis.max).toBeGreaterThanOrEqual(top);
      expect(axis.ticks.length - 1).toBeLessThanOrEqual(4);
      expect(axis.ticks[0]).toBe(0);
      expect(axis.ticks.at(-1)).toBe(axis.max);
    }
  });
  it("keeps counts whole", () => {
    expect(niceAxis(1, { integer: true }).ticks).toEqual([0, 1]);
    expect(niceAxis(3, { integer: true }).ticks).toEqual([0, 1, 2, 3]);
    expect(niceAxis(2.4, { integer: true }).ticks).toEqual([0, 1, 2, 3]);
    expect(niceAxis(1).ticks).toEqual([0, 0.5, 1]); // while a measure that is not a count may be fractional
  });
  it("survives no data and junk", () => {
    expect(niceAxis(0)).toEqual({ max: 1, ticks: [0, 1] });
    expect(niceAxis(Number.NaN).max).toBe(1);
    expect(niceAxis(-5).max).toBe(1);
    expect(niceAxis(Number.POSITIVE_INFINITY).max).toBe(1);
  });
});

describe("linePath", () => {
  it("joins the points and starts a new stroke after a gap", () => {
    expect(linePath([{ x: 0, y: 1 }, { x: 10, y: 2 }])).toBe("M0,1 L10,2");
    expect(linePath([{ x: 0, y: 1 }, null, { x: 10, y: 2 }, { x: 20, y: 3 }])).toBe("M0,1 M10,2 L20,3");
    expect(linePath([])).toBe("");
  });
});
