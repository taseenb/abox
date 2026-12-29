import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { motionKey, MotionProvider, MotionToggle, useMotion } from "./motion";

function Probe() {
  const { on, setting, reduced } = useMotion();
  return <p data-testid="motion">{JSON.stringify({ on, setting, reduced })}</p>;
}

const state = () => JSON.parse(screen.getByTestId("motion").textContent ?? "{}") as { on: boolean; setting: boolean; reduced: boolean };

const original = window.matchMedia;
afterEach(() => {
  window.matchMedia = original;
  delete document.documentElement.dataset.motion;
});

function reduceMotion() {
  window.matchMedia = vi.fn((query: string) => ({ ...original(query), matches: query === "(prefers-reduced-motion: reduce)" })) as typeof window.matchMedia;
}

describe("the motion switch", () => {
  it("keeps one setting per box, and one for a page that does not know its box", () => {
    expect(motionKey("my-box")).toBe("abox-web-motion:my-box");
    expect(motionKey(null)).toBe("abox-web-motion");
    expect(motionKey("")).toBe("abox-web-motion");
  });

  it("is on by default, marks <html>, and the button turns it off and keeps that for the box", () => {
    render(
      <MotionProvider box="my-box">
        <Probe />
        <MotionToggle />
      </MotionProvider>,
    );
    expect(state()).toEqual({ on: true, setting: true, reduced: false });
    expect(document.documentElement.dataset.motion).toBe("on");
    const button = screen.getByRole("button", { name: "Motion: on. Turn it off" });
    expect(button).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(button);
    expect(state().on).toBe(false);
    expect(document.documentElement.dataset.motion).toBe("off");
    expect(window.localStorage.getItem("abox-web-motion:my-box")).toBe("off");
    expect(screen.getByRole("button", { name: "Motion: off. Turn it on" })).toHaveAttribute("aria-pressed", "false");
  });

  it("reads another box's own setting when the box changes", () => {
    window.localStorage.setItem("abox-web-motion:vm", "off");
    const { rerender } = render(
      <MotionProvider box="my-box">
        <Probe />
      </MotionProvider>,
    );
    expect(state().on).toBe(true);
    rerender(
      <MotionProvider box="vm">
        <Probe />
      </MotionProvider>,
    );
    expect(state().on).toBe(false);
  });

  it("stays off under the system's reduced motion, whatever the setting, and the button says why", () => {
    reduceMotion();
    render(
      <MotionProvider box="my-box">
        <Probe />
        <MotionToggle />
      </MotionProvider>,
    );
    expect(state()).toEqual({ on: false, setting: true, reduced: true });
    expect(document.documentElement.dataset.motion).toBe("off");
    expect(screen.getByRole("button", { name: "Motion: off because the system asks for reduced motion" })).toBeDisabled();
  });

  it("moves nothing without a provider (a component on its own)", () => {
    render(<Probe />);
    expect(state()).toEqual({ on: false, setting: false, reduced: false });
  });
});
