import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { liveRun } from "@/test-data";
import { fakeApi, IDLE, json } from "@/test-server";
import { renderView } from "@/test-render";

import { SwarmPage } from "./swarm";

describe("SwarmPage", () => {
  it("draws the runs in flight from /api/live, with how many agents are at work", async () => {
    fakeApi({ "/api/live": () => json(200, { ...IDLE, runs: [liveRun(), liveRun({ run_id: "run-2", thread: "acme/api#8", slot: 2, phase: "triaging", agents: [] })] }) });
    renderView(<SwarmPage />, "/swarm");
    expect(await screen.findByText("2 runs in flight · 5 agents, 3 at work")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Swarm" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "acme/api#7" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "acme/api#8" })).toHaveTextContent("No agent has started yet.");
  });

  it("counts a waiting run apart from those in flight", async () => {
    const waits = liveRun({ run_id: "run-2", thread: "acme/api#8", phase: "waiting", waiting: "no areas", slot: null, agents: [] });
    fakeApi({ "/api/live": () => json(200, { ...IDLE, runs: [liveRun(), waits] }) });
    renderView(<SwarmPage />, "/swarm");
    expect(await screen.findByText("1 run in flight, 1 waiting · 5 agents, 3 at work")).toBeInTheDocument();
  });

  it("draws the box, from the corner or from above, and keeps the choice for the next visit", async () => {
    fakeApi({ "/api/live": () => json(200, { ...IDLE, runs: [liveRun()] }) });
    const first = renderView(<SwarmPage />, "/swarm");
    const figure = await screen.findByRole("img", { name: "1 run in flight. acme/api#7: Building" });
    expect(figure).toHaveAttribute("data-figure", "corner");
    fireEvent.click(screen.getByRole("tab", { name: "From above" }));
    expect(screen.getByRole("img")).toHaveAttribute("data-figure", "above");
    first.unmount();
    renderView(<SwarmPage />, "/swarm");
    expect(await screen.findByRole("img")).toHaveAttribute("data-figure", "above");
  });

  it("says when the box is idle", async () => {
    fakeApi({});
    renderView(<SwarmPage />, "/swarm");
    expect(await screen.findByText("No run is in flight. The agents are waiting.")).toBeInTheDocument();
    expect(screen.getByText("0 runs in flight · 0 agents, 0 at work")).toBeInTheDocument();
  });

  it("says when the box does not answer", async () => {
    fakeApi({ "/api/live": () => json(500, { error: "boom" }) });
    renderView(<SwarmPage />, "/swarm");
    expect(await screen.findByText("Could not read what the box is doing")).toBeInTheDocument();
  });
});
