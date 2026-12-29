import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

import { wave } from "@brand/gen/wave.ts";

import { LiveStatus } from "./live-status";

// the live answer, set by each step
const live = vi.hoisted(() => ({ current: { data: undefined as unknown, dataUpdatedAt: 0, isError: false, error: null as unknown } }));
vi.mock("@/lib/live", () => ({ useLive: () => live.current, useNow: () => 0 }));
vi.mock("@/lib/router", () => ({ Link: ({ children }: { children: ReactNode }) => <a>{children}</a> }));

const answer = (inFlight: number, at: number) => {
  const runs = Array.from({ length: inFlight }, (_, k) => ({ run_id: `r${k}`, thread: `acme/web#${k}`, phase: "building", agents: [] }));
  live.current = { data: { runs }, dataUpdatedAt: at, isError: false, error: null };
};
const line = (node: HTMLElement) => node.querySelector("svg path.stroke-edge")?.getAttribute("d");
const drawn = (values: number[]) => wave({ width: 64, height: 16, values }).d;

describe("LiveStatus's line", () => {
  it("draws the runs in flight at each of the last 16 answers, oldest first; [0] before the first answer", () => {
    live.current = { data: undefined, dataUpdatedAt: 0, isError: false, error: null };
    const { container, rerender } = render(<LiveStatus />);
    expect(line(container)).toBe(drawn([0]));
    const counts = [0, 2, 3, 0, 4, 2, 2, 0, 3, 3, 4, 0, 2, 0, 0, 3, 4, 2, 0, 2];
    counts.forEach((n, i) => {
      answer(n, i + 1);
      rerender(<LiveStatus />);
      expect(line(container)).toBe(drawn(counts.slice(Math.max(0, i - 15), i + 1)));
    });
    expect(drawn(counts.slice(-16))).not.toBe(drawn(counts.slice(-16).reverse()));
  });
});

describe("LiveStatus's square", () => {
  const at = (...agents: [string, string][]) => {
    live.current = { data: { runs: [{ run_id: "r", thread: "acme/web#1", phase: "building", agents: agents.map(([agent, state]) => ({ agent, state })) }] }, dataUpdatedAt: 1, isError: false, error: null };
    return render(<LiveStatus />).container.innerHTML;
  };
  it("has the colour of the agent at work, and no agent's colour while none works", () => {
    expect(at(["triage", "done"], ["lead", "active"])).toContain("--neon-lead");
    expect(at(["lead", "active"], ["builder", "active"])).toContain("--neon-builder");
    expect(at(["triage", "done"])).not.toContain("--neon-");
  });
});
