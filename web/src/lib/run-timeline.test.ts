import { describe, expect, it } from "vitest";

import type { RunSession } from "@api/types";

import { runDetail } from "@/test-data";

import { shownWord } from "./outcome";
import { place, roleColour, roleOf, stageName, stepName, ticks, timelineOf } from "./run-timeline";
import { wordsIn } from "./words";
import { GITHUB_LIVE_WORDS, OTHER_LIVE_WORDS } from "@/test-server";

const T0 = Date.parse("2026-11-10T10:00:00Z");
const at = (seconds: number) => new Date(T0 + seconds * 1000).toISOString();

const session = (id: string, agent: string | null, parent: string | null, from: number | null, to: number | null): RunSession => ({
  id,
  agent,
  parent,
  model: "deepseek/flash",
  variant: null,
  started_at: from === null ? null : at(from),
  ended_at: to === null ? null : at(to),
  cost_usd: 0.1,
  tokens: null,
  unpriced: false,
});

describe("timelineOf", () => {
  it("says of a run that handed off to which session, and numbers its leads", () => {
    const model = timelineOf(runDetail({
      sessions: [{ ...session("a", "lead", null, 5, 50), session: 1 }, { ...session("b", "lead", null, 60, 90), session: 2 }],
      stages: [{ ts: at(60), stage: "rotated", fields: { number: 2, from: "a" } }, { ts: at(95), stage: "run_finished", fields: {} }],
    }), T0 + 999_000);
    expect(model.lanes.map((lane) => lane.name)).toEqual(["lead, session 1", "lead, session 2"]);
    expect(model.marks.map((mark) => mark.name)).toEqual(["handed off to session 2", "run finished"]);
  });

  it("orders the sessions as a tree, the lead's children under it by their start, and numbers several builders", () => {
    const detail = runDetail({
      sessions: [
        session("rev", "reviewer", "lead", 120, 140),
        session("b2", "builder", "lead", 60, 100),
        session("lead", "lead", null, 5, 150),
        session("b1", "builder", "lead", 20, 50),
        session("tri", "triage", null, 0, 4),
      ],
    });
    const model = timelineOf(detail, T0 + 999_000);
    expect(model.lanes.map((lane) => [lane.name, lane.depth])).toEqual([
      ["triager", 0],
      ["lead", 0],
      ["builder 1", 1],
      ["builder 2", 1],
      ["reviewer", 1],
    ]);
    expect(model.lanes.map((lane) => lane.role)).toEqual(["triage", "lead", "builder", "builder", "reviewer"]);
    expect(model.spans).toBe(true);
  });

  it("names a lone builder without a number", () => {
    const model = timelineOf(runDetail(), T0);
    expect(model.lanes.map((lane) => lane.name)).toEqual(["lead", "builder"]);
  });

  it("runs the axis from the first moment to the last of a finished run", () => {
    const model = timelineOf(runDetail(), T0 + 3_600_000);
    expect(model.start).toBe(T0);
    expect(model.end).toBe(T0 + 160_000);
  });

  it("runs a running run's open lanes, and the axis, to now", () => {
    const now = T0 + 200_000;
    const detail = runDetail({ sessions: [session("lead", "lead", null, 5, null), session("b1", "builder", "lead", 20, 60)] }, { outcome: "running" });
    const model = timelineOf(detail, now);
    expect(model.end).toBe(now);
    expect(model.lanes[0]).toMatchObject({ open: true, end: now });
    expect(model.lanes[1]).toMatchObject({ open: false, end: T0 + 60_000 });
  });

  it("ends a finished run's lane whose end was never written at the run's last moment", () => {
    const detail = runDetail({ sessions: [session("lead", "lead", null, 5, null)] });
    const model = timelineOf(detail, T0 + 3_600_000);
    expect(model.lanes[0]).toMatchObject({ open: true, end: T0 + 160_000 });
  });

  it("says when no session has a span", () => {
    const model = timelineOf(runDetail({ sessions: [session("lead", "lead", null, null, null)] }), T0);
    expect(model.spans).toBe(false);
    expect(model.lanes[0]).toMatchObject({ start: null, end: null, open: false });
  });

  it("keeps the steps' times and the ledger's moments", () => {
    const detail = runDetail({
      steps: [
        { step: "export", started: at(100), ended: at(102), ms: 2000, outcome: "ok" },
        { step: "push", started: null, ended: at(110), ms: null, outcome: "skipped" },
      ],
    });
    const model = timelineOf(detail, T0);
    expect(model.steps.map((step) => [step.step, step.start, step.end])).toEqual([
      ["export", T0 + 100_000, T0 + 102_000],
      ["push", null, T0 + 110_000],
    ]);
    expect(model.marks.map((mark) => mark.stage)).toEqual(["triage_started", "tests", "run_finished"]);
  });

  it("lays out a cycle the ledger should never hold, flat", () => {
    const model = timelineOf(runDetail({ sessions: [session("a", "lead", "b", 0, 10), session("b", "builder", "a", 2, 8)] }), T0);
    expect(model.lanes.map((lane) => lane.session.id).sort()).toEqual(["a", "b"]);
  });
});

describe("place and ticks", () => {
  const model = { start: 0, end: 10_000 };

  it("places a span in percent, at least a sliver, never past either end", () => {
    expect(place(model, 2_500, 5_000)).toEqual({ left: 25, width: 25 });
    expect(place(model, 5_000, 5_000).width).toBe(0.5);
    expect(place(model, -1_000, 20_000)).toEqual({ left: 0, width: 100 });
  });

  it("labels the axis at its quarters with the elapsed seconds", () => {
    expect(ticks(model)).toEqual([
      { at: 0, seconds: 0 },
      { at: 25, seconds: 2.5 },
      { at: 50, seconds: 5 },
      { at: 75, seconds: 7.5 },
      { at: 100, seconds: 10 },
    ]);
  });
});

describe("roles", () => {
  it("gives a known agent its role's colour and any other the first spare hue", () => {
    expect(roleOf("reviewer")).toBe("reviewer");
    expect(roleOf("docs-writer")).toBe("other");
    expect(roleOf(null)).toBe("other");
    expect(roleColour("lead")).toBe("var(--agent-lead)");
    expect(roleColour("other")).toBe("var(--agent-spare1)");
  });
});

describe("the ledger's words as the user reads them", () => {
  it("shows GitHub's words for the repo host's things, never the ledger's", () => {
    const w = wordsIn(GITHUB_LIVE_WORDS, "github");
    expect(shownWord("change-merged", w)).toBe("pull request merged");
    expect(shownWord("change-closed", w)).toBe("pull request closed");
    expect(shownWord("thread-closed", w)).toBe("issue closed");
    expect(stepName("change", w)).toBe("pull request");
    expect(stepName("scan", w)).toBe("secret scan");
    expect(stageName("change_ended", w)).toBe("pull request ended");
    expect(stageName("thread_closed", w)).toBe("issue closed");
    expect(stageName("run_finished", w)).toBe("run finished");
  });

  it("shows another provider's words, and the neutral ones when none was given", () => {
    const w = wordsIn(OTHER_LIVE_WORDS, "forge");
    expect(shownWord("change-merged", w)).toBe("merge request merged");
    expect(shownWord("thread-closed", w)).toBe("ticket closed");
    expect(stageName("change_ended", w)).toBe("merge request ended");
    expect(shownWord("change-merged")).toBe("change merged");
    expect(shownWord("thread-closed", wordsIn(OTHER_LIVE_WORDS, "github"))).toBe("thread closed");
    expect(stepName("change")).toBe("change");
  });

  it("shows a word it does not know as it is", () => {
    expect(shownWord("pull-merged")).toBe("pull-merged");
  });
});
