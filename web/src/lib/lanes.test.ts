import { describe, expect, it } from "vitest";

import { liveRun, runDetail } from "@/test-data";

import { lanesOf, MOST_LANES, workedOn, workedWords } from "./lanes";

const run = (id: string, slot: number | null) => liveRun({ run_id: id, slot, ...(slot === null ? { phase: "waiting" } : {}) });
const ids = (runs: readonly { run_id: string }[]) => runs.map((one) => one.run_id).join(" ");

describe("lanesOf", () => {
  it("gives each run a lane and draws no empty one: the runs at work, then the waiting ones", () => {
    expect(ids(lanesOf([run("b", 2), run("a", 0)]).runs)).toBe("a b");
    expect(ids(lanesOf([run("w", null), run("a", 0)]).runs)).toBe("a w");
    expect(lanesOf([])).toEqual({ runs: [], more: 0 });
  });

  it("draws the most at most, and counts the others", () => {
    const many = lanesOf([run("w", null), ...Array.from({ length: MOST_LANES + 2 }, (_, n) => run(String(n), n))]);
    expect([many.runs.length, many.more, many.runs.some((one) => one.run_id === "w")]).toEqual([MOST_LANES, 3, false]);
  });
});

describe("workedOn", () => {
  it("names the agents a record's sessions, stages and review rounds show", () => {
    expect(workedWords(workedOn(runDetail()))).toBe("The triager, the lead, the builder and the reviewer worked on it");
    const detail = runDetail({ stages: [{ ts: "2026-11-10T10:00:00Z", stage: "correction_started", fields: {} }], sessions: [] }, { review_rounds: 1 });
    expect(workedOn(detail)).toEqual(["lead", "reviewer"]);
    expect(workedWords([])).toBe("No agent worked on it");
    expect(workedWords(["lead"])).toBe("The lead worked on it");
  });
});
