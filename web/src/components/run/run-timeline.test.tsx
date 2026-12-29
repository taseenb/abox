import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { RunSession } from "@api/types";

import { runDetail } from "@/test-data";

import { RunTimeline } from "./run-timeline";

const session = (id: string, agent: string, parent: string | null, from: string | null, to: string | null): RunSession => ({
  id,
  agent,
  parent,
  model: "deepseek/flash",
  variant: null,
  started_at: from,
  ended_at: to,
  cost_usd: 0.1,
  tokens: null,
  unpriced: false,
});

const lanes = () => within(screen.getByRole("list", { name: "Timeline lanes" }));

describe("RunTimeline", () => {
  it("draws a lane per session from the ledger alone: no trail, so the names are not buttons", () => {
    render(<RunTimeline detail={runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })} />);
    expect(screen.getByRole("heading", { name: "Timeline" })).toBeInTheDocument();
    expect(screen.getByText("2 agent sessions · 2 m 40 s")).toBeInTheDocument();
    expect(lanes().getByRole("img", { name: /^lead: 2 m 15 s, from / })).toBeInTheDocument();
    expect(lanes().getByRole("img", { name: /^builder: 1 m 10 s, from / })).toBeInTheDocument();
    expect(lanes().queryByRole("button")).toBeNull();
    expect(lanes().getAllByRole("img", { name: /^(triage started|tests|run finished) at / })).toHaveLength(3);
  });

  it("names a lane's session for the trail below when there is one", () => {
    const onSession = vi.fn();
    render(<RunTimeline detail={runDetail()} onSession={onSession} />);
    fireEvent.click(lanes().getByRole("button", { name: "builder" }));
    expect(onSession).toHaveBeenCalledWith("ses_build");
  });

  it("numbers several builders and indents the lead's children", () => {
    const detail = runDetail({
      sessions: [
        session("lead", "lead", null, "2026-11-10T10:00:05Z", "2026-11-10T10:02:20Z"),
        session("b2", "builder", "lead", "2026-11-10T10:01:00Z", "2026-11-10T10:01:40Z"),
        session("b1", "builder", "lead", "2026-11-10T10:00:20Z", "2026-11-10T10:00:50Z"),
      ],
    });
    render(<RunTimeline detail={detail} />);
    const names = lanes()
      .getAllByRole("listitem")
      .map((item) => item.textContent);
    expect(names.slice(0, 3).map((text) => text?.split("deepseek")[0])).toEqual(["lead", "builder 1", "builder 2"]);
    expect(lanes().getByText("builder 1").parentElement).toHaveStyle({ paddingLeft: "14px" });
  });

  it("draws a running run's open lane up to now", () => {
    const detail = runDetail({ sessions: [session("lead", "lead", null, "2026-11-10T10:00:05Z", null)] }, { outcome: "running" });
    render(<RunTimeline detail={detail} />);
    const bar = lanes().getByRole("img", { name: /^lead: .*still at work/ });
    expect(bar).toHaveAttribute("data-open");
    expect(screen.getByText(/so far$/)).toBeInTheDocument();
  });

  it("draws the delivery's steps with their outcomes, a shortcut's skipped step as a mark at its end", () => {
    const detail = runDetail({
      steps: [
        { step: "export", started: "2026-11-10T10:02:21Z", ended: "2026-11-10T10:02:22Z", ms: 1000, outcome: "ok" },
        { step: "tests", started: "2026-11-10T10:02:22Z", ended: "2026-11-10T10:02:30Z", ms: 8000, outcome: "failed" },
        { step: "push", started: null, ended: "2026-11-10T10:02:31Z", ms: null, outcome: "skipped" },
      ],
    });
    render(<RunTimeline detail={detail} />);
    const steps = within(lanes().getByText("Delivery steps").closest("li") as HTMLElement);
    expect(steps.getByRole("img", { name: "export: ok, 1 s" })).toHaveAttribute("data-outcome", "ok");
    expect(steps.getByRole("img", { name: "tests: failed, 8 s" })).toHaveAttribute("data-outcome", "failed");
    const skipped = steps.getByRole("img", { name: "push: skipped" });
    expect(skipped).toHaveAttribute("data-outcome", "skipped");
    expect(skipped.style.width).toBe("");
  });

  it("has no steps lane without steps", () => {
    render(<RunTimeline detail={runDetail()} />);
    expect(screen.queryByText("Delivery steps")).toBeNull();
  });

  it("says when the ledger has no spans and keeps its moments", () => {
    render(<RunTimeline detail={runDetail({ sessions: [session("lead", "lead", null, null, null)] })} />);
    expect(screen.getByText(/no session spans because the run is older than abox 0\.8\.3/)).toBeInTheDocument();
    expect(lanes().queryByText("lead")).toBeNull();
    expect(lanes().getAllByRole("img", { name: / at / })).toHaveLength(3);
  });

  it("says when the ledger lists no session, and that a running run's are recorded when it ends", () => {
    const { unmount } = render(<RunTimeline detail={runDetail({ sessions: [] })} />);
    expect(screen.getByText("The ledger lists no agent's session for this run.")).toBeInTheDocument();
    unmount();
    render(<RunTimeline detail={runDetail({ sessions: [] }, { outcome: "running" })} />);
    expect(screen.getByText(/records the agents' sessions when the run ends\. The lane above shows the agents at work/)).toBeInTheDocument();
  });
});
