import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { MotionProvider } from "@/lib/motion";

import { Wave } from "./wave";

describe("Wave", () => {
  it("draws the same line twice from one seed, another from another seed, and steps from values", () => {
    const d = (node: HTMLElement) => node.querySelector("path")?.getAttribute("d");
    const a = d(render(<Wave width={64} height={16} seed="heartbeat" />).container);
    expect(a).toBe(d(render(<Wave width={64} height={16} seed="heartbeat" />).container));
    expect(a).not.toBe(d(render(<Wave width={64} height={16} seed="another" />).container));
    expect(d(render(<Wave width={40} height={10} values={[1, 3, 2]} />).container)).toMatch(/^M[\d. ]+H[\d.]+V/);
  });

  it("breathes its last point only while live and with motion on: with motion off no animation class is drawn", () => {
    const dot = (node: HTMLElement) => node.querySelector("circle")?.getAttribute("class") ?? "";
    expect(dot(render(<Wave width={64} height={16} live />).container)).not.toMatch(/animate/);
    const wrap = (live: boolean) =>
      render(
        <MotionProvider box={null}>
          <Wave width={64} height={16} live={live} />
        </MotionProvider>,
      ).container;
    expect(dot(wrap(true))).toMatch(/animate-breath/);
    expect(dot(wrap(false))).not.toMatch(/animate/);
  });
});
