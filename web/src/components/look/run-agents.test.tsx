import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { liveRun } from "@/test-data";
import { renderView } from "@/test-render";

import { RunAgentsList } from "./run-agents";

describe("RunAgentsList", () => {
  it("says what the figure leaves out: each agent's model, state, cost and who started it, and the run's slot and cost", () => {
    renderView(<RunAgentsList run={liveRun({ agents_more: 2 })} />);
    const run = screen.getByRole("region", { name: "acme/api#7" });
    expect(within(run).getByRole("link", { name: "acme/api#7" })).toHaveAttribute("href", "/runs/run-1");
    expect(run).toHaveTextContent("Building");
    expect(run).toHaveTextContent("slot 1 · 7 agents, 3 at work · $0.20");
    const rows = within(within(run).getByRole("list", { name: "The agents of acme/api#7" })).getAllByRole("listitem");
    expect(rows).toHaveLength(5);
    expect(rows[2]).toHaveTextContent(/^builder 1.*started by the lead.*at work.*\$/);
    expect(rows[2]).toHaveTextContent(liveRun().agents[3]?.model ?? "no model yet");
    expect(rows[4]).toHaveTextContent("between turns");
    expect(run).toHaveTextContent("and 2 more agents the box does not list");
  });

  it("says why a run waits, and that it has no agent", () => {
    renderView(<RunAgentsList run={liveRun({ phase: "waiting", waiting: "run 12 named no areas", slot: null, agents: [] })} />);
    expect(screen.getByText("Waiting: run 12 named no areas")).toBeInTheDocument();
    expect(screen.getByText("No agent works on it while it waits.")).toBeInTheDocument();
  });
});
