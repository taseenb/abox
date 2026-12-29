import { describe, expect, it } from "vitest";

import { liveRun } from "@/test-data";
import { IDLE } from "@/test-server";

import { boxWords, flightWords, liveWords, titleOf } from "./live-words";

const words = (patch: Parameters<typeof liveRun>[0]) => liveWords(liveRun(patch));

describe("liveWords", () => {
  it("says the step in flight before the phase, and 'In flight' without either", () => {
    expect(words({ phase: "building", step: "verifying" })).toBe("Verifying the change");
    expect(words({ phase: "triaging", step: "starting building" })).toBe("Starting the build");
    expect(words({ phase: "correcting" })).toBe("Correcting");
    expect(words({ phase: null })).toBe("In flight");
    expect(words({ phase: "building", session: 3 })).toBe("Building, session 3");
    expect(words({ phase: "dreaming" })).toBe("dreaming");
  });

  it("says why a run waits, in agentd's words", () => {
    expect(words({ phase: "waiting", waiting: "run 12 is changing `src/api`" })).toBe("Waiting: run 12 is changing src/api");
    expect(words({ phase: "waiting" })).toBe("Waiting for a slot");
  });
});

describe("the words of a figure", () => {
  it("say how many runs are in flight and what each does", () => {
    const runs = [liveRun({ step: "delivering" }), liveRun({ run_id: "run-2", thread: "acme/api#8", project: "shop", phase: "waiting", waiting: "no areas" })];
    expect(boxWords(runs, IDLE.words)).toBe("1 run in flight, 1 waiting. acme/api#7: Delivering the pull request; acme/api#8 (shop): Waiting: no areas");
    expect(boxWords([], IDLE.words)).toBe("No run is in flight. The agents are waiting.");
    expect(flightWords([])).toBe("");
    expect(titleOf(liveRun())).toBe("acme/api#7");
  });
});
