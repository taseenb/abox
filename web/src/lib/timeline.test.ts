import type { RunStage, TrailRecord } from "@api/types";
import { describe, expect, it } from "vitest";

import { mergeTimeline } from "./timeline";

const stage = (ts: string, name: string): RunStage => ({ ts, stage: name, fields: {} });
const record = (n: number, ts: string): TrailRecord => ({ v: 1, ts, run_id: "r", source: "github", thread: "a/b#1", repo: "a/b", session: "ses_1", parent: null, agent: "lead", n, kind: "assistant" });
const names = (items: ReturnType<typeof mergeTimeline>) => items.map((i) => (i.type === "stage" ? `stage:${i.stage.stage}` : `n:${i.record.n}`));

const STAGES = [stage("2026-11-10T10:00:00Z", "triage_started"), stage("2026-11-10T10:00:30Z", "build_started"), stage("2026-11-10T10:05:00Z", "tests"), stage("2026-11-10T10:06:00Z", "run_finished")];
const RECORDS = [record(1, "2026-11-10T10:00:10Z"), record(2, "2026-11-10T10:00:40Z"), record(3, "2026-11-10T10:04:00Z")];

describe("mergeTimeline", () => {
  it("interleaves stages and records by time when the whole trail is loaded", () => {
    expect(names(mergeTimeline(STAGES, RECORDS, { fromStart: true, complete: true }))).toEqual([
      "stage:triage_started",
      "n:1",
      "stage:build_started",
      "n:2",
      "n:3",
      "stage:tests",
      "stage:run_finished",
    ]);
  });

  it("leaves out the stages after the last record while more is still to load", () => {
    expect(names(mergeTimeline(STAGES, RECORDS, { fromStart: true, complete: false }))).toEqual(["stage:triage_started", "n:1", "stage:build_started", "n:2", "n:3"]);
  });

  it("leaves out the stages before the first record when the list starts in the middle", () => {
    expect(names(mergeTimeline(STAGES, RECORDS.slice(1), { fromStart: false, complete: true }))).toEqual(["n:2", "n:3", "stage:tests", "stage:run_finished"]);
  });

  it("shows the stages alone when a run has a trail with no records at all, and nothing is missing", () => {
    expect(names(mergeTimeline(STAGES, [], { fromStart: true, complete: true }))).toHaveLength(4);
    expect(mergeTimeline(STAGES, [], { fromStart: false, complete: true })).toEqual([]);
    expect(mergeTimeline(STAGES, [], { fromStart: true, complete: false })).toEqual([]);
  });

  it("puts a stage before a record of the same instant and keeps each kind's own order", () => {
    const same = "2026-11-10T10:00:10Z";
    const merged = mergeTimeline([stage(same, "a"), stage(same, "b")], [record(1, same), record(2, same)], { fromStart: true, complete: true });
    expect(names(merged)).toEqual(["stage:a", "stage:b", "n:1", "n:2"]);
  });

  it("keeps the records in the server's order even when their times are not in order (concurrent sessions), and puts a stage before the first later record", () => {
    const records = [record(1, "2026-11-10T10:00:10Z"), record(2, "2026-11-10T10:00:40Z"), record(3, "2026-11-10T10:00:20Z"), record(4, "2026-11-10T10:00:50Z")];
    const merged = mergeTimeline([stage("2026-11-10T10:00:30Z", "mid")], records, { fromStart: true, complete: true });
    // n:3 is earlier than the stage by its clock but follows n:2 in the trail's order, and stays there
    expect(names(merged)).toEqual(["n:1", "stage:mid", "n:2", "n:3", "n:4"]);
  });

  it("does not move a row already shown when more records arrive", () => {
    const first = names(mergeTimeline(STAGES, RECORDS.slice(0, 2), { fromStart: true, complete: false }));
    const more = names(mergeTimeline(STAGES, RECORDS, { fromStart: true, complete: false }));
    expect(more.slice(0, first.length)).toEqual(first);
  });

  it("treats a time it cannot read as the start of time, without throwing", () => {
    const merged = mergeTimeline([stage("garbage", "x")], [record(1, "2026-11-10T10:00:00Z")], { fromStart: true, complete: true });
    expect(names(merged)).toEqual(["stage:x", "n:1"]);
  });
});
