import { describe, expect, it } from "vitest";

import { liveAgent, liveRun } from "@/test-data";

import { agentsOf, orderRuns } from "./swarm";

describe("agentsOf", () => {
  it("lists the agents in the order they started, each one followed by those it started, builders numbered", () => {
    expect(agentsOf(liveRun().agents).map((one) => [one.name, one.role, one.parent])).toEqual([
      ["triager", "triage", null],
      ["lead", "lead", null],
      ["builder 1", "builder", "lead"],
      ["builder 2", "builder", "lead"],
      ["reviewer", "reviewer", "lead"],
    ]);
  });

  it("names a lone builder without a number, an unknown agent by its name, a nameless one 'session'", () => {
    const named = agentsOf([liveAgent("lead", "lead", null, 0), liveAgent("b", "builder", "lead", 1), liveAgent("x", "docs-writer", "lead", 2), liveAgent("y", null, "lead", 3)]);
    expect(named.map((one) => [one.name, one.role])).toEqual([
      ["lead", "lead"],
      ["builder", "builder"],
      ["docs-writer", "other"],
      ["session", "other"],
    ]);
  });

  it("takes an agent whose parent it does not list as nobody's, and survives a cycle", () => {
    expect(agentsOf([liveAgent("b", "builder", "gone", 1)]).map((one) => one.parent)).toEqual([null]);
    expect(agentsOf([liveAgent("a", "lead", "b", 0), liveAgent("b", "builder", "a", 1)]).map((one) => one.agent.session)).toEqual(["a", "b"]);
    const leads = [{ ...liveAgent("a", "lead", null, 0, "done"), number: 2 }, liveAgent("b", "builder", "a", 1, "done"), { ...liveAgent("c", "lead", null, 2), number: 3 }];
    expect(agentsOf(leads).map((one) => [one.name, one.parent])).toEqual([["lead, session 2", null], ["builder", "lead, session 2"], ["lead, session 3", null]]);
    expect(agentsOf([])).toEqual([]);
  });
});

describe("orderRuns", () => {
  it("lays the runs out by slot, a waiting one last", () => {
    const runs = [liveRun({ run_id: "w", slot: null, phase: "waiting" }), liveRun({ run_id: "b", slot: 2 }), liveRun({ run_id: "a", slot: 1 })];
    expect(orderRuns(runs).map((r) => r.run_id)).toEqual(["a", "b", "w"]);
  });
});
