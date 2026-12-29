import type { Event, Part } from "@brand/atlas/tape.ts";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { NEUTRAL_WORDS } from "@/lib/words";

import type { Moment, Replay } from "./atlas";
import { ReplayBar } from "./replay";

let heard: Moment | null = null;
const player = { set: vi.fn(), run: vi.fn(), seek: vi.fn(), listen: vi.fn((next: Moment | null) => void (heard = next)), destroy: vi.fn() };
const part = (who: Part["who"], from: number, to: number, seconds: number) => ({ who, from, to, seconds });
const event = (at: number, seconds: number, more: object) => ({ at, seconds, event: { at: seconds, ...more } as Event });
const REPLAY: Replay = {
  length: 20,
  seconds: 300,
  parts: [part("none", 0, 4, 5), part("builder", 4, 18, 290), part("none", 18, 20, 5)],
  events: [event(3, 0, { stage: "run_started" }), event(4, 5, { stage: "agent", role: "builder", state: "active" }), event(8, 60, { stage: "agent", role: "lead", state: "idle" }), event(18, 295, { stage: "run_finished", verdict: "delivered" })],
};
const bar = (more: Partial<Parameters<typeof ReplayBar>[0]> = {}) => render(<ReplayBar replay={REPLAY} player={player} aims words={NEUTRAL_WORDS} {...more} />);
const moment = (at: number, seconds: number) => act(() => heard?.(at, seconds));
const slider = () => screen.getByRole("slider", { name: "The moment of the run" });

beforeEach(() => void vi.clearAllMocks());

describe("ReplayBar", () => {
  it("opens at the end, plays when it is asked to, and stops at the end by itself", () => {
    bar();
    expect(slider()).toHaveAttribute("aria-valuetext", "5:00 of 5:00: The run ends: delivered");
    expect(player.run).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(player.run).toHaveBeenLastCalledWith(true);
    moment(0, 0);
    expect(slider()).toHaveAttribute("aria-valuetext", "0:00 of 5:00: the task comes in");
    moment(5, 21.4);
    expect(slider()).toHaveAttribute("aria-valuetext", "0:21 of 5:00: Builder starts");
    expect(slider().style.getPropertyValue("--at")).toBe("25%");
    fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    expect(player.run).toHaveBeenLastCalledWith(false);
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    moment(20, 300);
    expect(screen.getByRole("button", { name: "Play" })).toBeInTheDocument();
  });

  it("goes to a moment from the bar, from its keys and from an event, and holds there", () => {
    bar();
    const track = slider();
    track.setPointerCapture = vi.fn();
    track.hasPointerCapture = () => true;
    vi.spyOn(track, "getBoundingClientRect").mockReturnValue({ left: 100, width: 200 } as DOMRect);
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    fireEvent.pointerDown(track, { clientX: 150 });
    expect(player.seek).toHaveBeenLastCalledWith(5);
    expect(screen.getByRole("button", { name: "Play" })).toBeInTheDocument();
    fireEvent.pointerMove(track, { clientX: 200 });
    expect(player.seek).toHaveBeenLastCalledWith(10);
    moment(10, 100);
    for (const [key, to] of [["ArrowLeft", 9], ["ArrowRight", 11], ["Home", 0], ["End", 20]] as const) {
      fireEvent.keyDown(track, { key });
      expect(player.seek).toHaveBeenLastCalledWith(to);
    }
    const events = within(screen.getByRole("list", { name: "The events of the run", hidden: true })).getAllByRole("button", { hidden: true });
    expect(events.map((one) => one.textContent)).toEqual(["0:00The run starts", "0:05Builder starts", "4:55The run ends: delivered"]);
    expect(events[1]).toHaveAttribute("aria-current", "step");
    fireEvent.click(events[2] as HTMLElement);
    expect(player.seek.mock.lastCall?.[0]).toBeCloseTo(18, 1);
  });

  it("says who had the run, and for how long", () => {
    const { container } = bar();
    expect([...container.querySelectorAll("[data-who]")].map((one) => one.getAttribute("title"))).toEqual(["no agent, 5 s", "builder, 4 m 50 s", "no agent, 5 s"]);
  });

  it("waits for the record, and leaves the player when it goes", () => {
    const { rerender, unmount } = bar({ replay: null });
    expect(screen.getByRole("button", { name: "Play" })).toBeDisabled();
    fireEvent.keyDown(slider(), { key: "Home" });
    fireEvent.pointerDown(slider(), { clientX: 1 });
    expect(player.seek).not.toHaveBeenCalled();
    rerender(<ReplayBar replay={REPLAY} player={player} aims={false} words={NEUTRAL_WORDS} />);
    expect(screen.getByText(/The trail of this run is gone/)).toBeInTheDocument();
    unmount();
    expect(heard).toBeNull();
  });
});
