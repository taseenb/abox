import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { BarSeries } from "./bar-series";
import { StatCard } from "@/components/stat-card";


const labels = ["Nov 1", "Nov 2", "Nov 3"];

describe("BarSeries", () => {
  it("draws one bar per value and labels the chart", () => {
    render(<BarSeries ariaLabel="Runs per day" labels={labels} series={[{ name: "Runs", values: [2, 4, 0], color: "var(--chart-1)" }]} />);
    const chart = screen.getByRole("img", { name: "Runs per day" });
    expect(chart.querySelectorAll("[data-bar]")).toHaveLength(3);
    expect(screen.getByText("Nov 2: Runs 4")).toBeInTheDocument();
  });

  it("scales bar heights to the axis (the tallest fills the plot, a zero has no height)", () => {
    render(<BarSeries ariaLabel="x" height={108} labels={labels} series={[{ name: "Runs", values: [2, 4, 0], color: "red" }]} />);
    const heights = [...screen.getByRole("img").querySelectorAll("[data-bar]")].map((r) => Number(r.getAttribute("data-height")));
    const plot = 108 - 8 - 22;
    expect(heights[1]).toBeCloseTo(plot, 5); // the axis of 4 ends at 4: the tallest bar reaches the top
    expect(heights[0]).toBeCloseTo(plot / 2, 5);
    expect(heights[2]).toBe(0);
  });

  it("stacks series into one bar whose top is the sum", () => {
    render(
      <BarSeries
        ariaLabel="x"
        height={108}
        stacked
        labels={["a"]}
        series={[
          { name: "Delivered", values: [3], color: "green" },
          { name: "Blocked", values: [1], color: "red" },
        ]}
      />,
    );
    const [delivered, blocked] = [...screen.getByRole("img").querySelectorAll("[data-bar]")] as [SVGPathElement, SVGPathElement];
    const plot = 108 - 8 - 22;
    expect(Number(delivered.getAttribute("data-height"))).toBeCloseTo((plot * 3) / 4, 5); // the foot of a stack has no gap under it
    expect(Number(blocked.getAttribute("data-height"))).toBeCloseTo(plot / 4 - 2, 5); // 2 units of air between the segments
    const at = (path: SVGPathElement, name: string) => Number(path.getAttribute(name));
    expect(at(blocked, "data-y") + at(blocked, "data-height")).toBeCloseTo(at(delivered, "data-y") - 2, 5);
    expect(screen.getAllByText("Delivered", { selector: "li" })).toHaveLength(1); // the legend, for more than one series
  });

  it("never makes a bar thicker than 24 units, and rounds the top but not the foot", () => {
    render(<BarSeries ariaLabel="few" labels={["a", "b"]} series={[{ name: "Runs", values: [2, 4], color: "red" }]} />);
    const path = screen.getByRole("img", { name: "few" }).querySelector("[data-bar]") as SVGPathElement;
    const d = path.getAttribute("d") ?? "";
    const xs = [...d.matchAll(/(-?\d+(?:\.\d+)?),/g)].map((m) => Number(m[1])); // every x coordinate of the path is followed by a comma
    expect(Math.max(...xs) - Math.min(...xs)).toBeLessThanOrEqual(24 + 1e-6);
    expect(Math.max(...xs) - Math.min(...xs)).toBeGreaterThan(20); // and it is a bar, not a hairline
    expect(d).toMatch(/Q/); // a rounded data end
    expect(d.startsWith("M")).toBe(true);
  });

  it("labels the axis with round numbers, and with whole numbers for counts", () => {
    const { rerender } = render(<BarSeries ariaLabel="Runs" integer labels={["a", "b"]} series={[{ name: "Runs", values: [1, 1], color: "red" }]} />);
    const axis = () => [...screen.getByRole("img", { name: "Runs" }).querySelectorAll("text")].map((t) => t.textContent).filter((t) => /^[\d.]+$/.test(t ?? ""));
    expect(axis()).toEqual(["0", "1"]); // not 0, 0.25, 0.5 ... for a count of 1
    rerender(<BarSeries ariaLabel="Runs" integer labels={["a", "b"]} series={[{ name: "Runs", values: [8, 3], color: "red" }]} />);
    expect(axis()).toEqual(["0", "2", "4", "6", "8"]);
  });

  it("offers every value as a table under the chart", () => {
    render(<BarSeries ariaLabel="Runs per day" labels={labels} series={[{ name: "Runs", values: [2, 4, 0], color: "red" }]} />);
    expect(screen.getByText("Show the numbers as a table")).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Runs per day", hidden: true });
    expect(within(table).getByRole("rowheader", { name: "Nov 2", hidden: true })).toBeInTheDocument();
    expect(within(table).getAllByRole("cell", { hidden: true }).map((cell) => cell.textContent)).toEqual(["2", "4", "0"]);
  });

  it("copes with no data and with all zeros", () => {
    const { rerender } = render(<BarSeries ariaLabel="empty" labels={[]} series={[]} />);
    expect(screen.getByRole("img", { name: "empty" }).querySelectorAll("[data-bar]")).toHaveLength(0);
    rerender(<BarSeries ariaLabel="zeros" labels={labels} series={[{ name: "Runs", values: [0, 0, 0], color: "red" }]} />);
    expect(screen.getByRole("img", { name: "zeros" }).querySelectorAll("[data-bar]")).toHaveLength(3);
  });

  it("formats axis values and tooltips with the given function", () => {
    render(<BarSeries ariaLabel="Cost" labels={["d"]} series={[{ name: "Cost", values: [0.5], color: "red" }]} formatValue={(v) => `$${v.toFixed(2)}`} />);
    expect(screen.getByText("d: Cost $0.50")).toBeInTheDocument();
    expect(screen.getByText("$0.00")).toBeInTheDocument();
  });
});

describe("ChartFrame", () => {
  it("draws at its card's pixel width with the scale's 12 px text, at the muted colour's full strength", () => {
    render(<BarSeries ariaLabel="Runs per day" labels={labels} series={[{ name: "Runs", values: [2, 4, 0], color: "var(--chart-1)" }]} />);
    const chart = screen.getByRole("img", { name: "Runs per day" });
    expect(chart.getAttribute("width")).toBe(chart.getAttribute("viewBox")?.split(" ")[2]);
    for (const text of chart.querySelectorAll("text")) {
      expect(text.getAttribute("font-size")).toBe("12");
      expect(text.hasAttribute("fill-opacity")).toBe(false);
    }
  });
});

describe("ChartFrame on a narrow card", () => {
  it("draws the last 7 days at the card's width, and its table keeps every day", () => {
    const was = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      constructor(private readonly callback: ResizeObserverCallback) {}
      observe() {
        this.callback([{ contentRect: { width: 350 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
    try {
      const days = Array.from({ length: 14 }, (_, i) => `Dec ${i + 1}`);
      render(<BarSeries ariaLabel="Runs per day" labels={days} series={[{ name: "Runs", values: days.map((_, i) => i + 1), color: "var(--chart-1)" }]} />);
      const chart = screen.getByRole("img", { name: "Runs per day" });
      expect(chart.getAttribute("width")).toBe("350");
      expect(chart.querySelectorAll("[data-bar]")).toHaveLength(7);
      const ticks = [...chart.querySelectorAll("text")].map((t) => t.textContent);
      expect(ticks).toContain("Dec 14");
      expect(ticks).not.toContain("Dec 1");
      expect(screen.getByRole("table", { hidden: true }).querySelectorAll("tbody tr")).toHaveLength(14);
    } finally {
      globalThis.ResizeObserver = was;
    }
  });
});

describe("StatCard's trend", () => {
  it("is the brand's Wave: a labelled line of steps (H and V only), its last point a still dot", () => {
    render(<StatCard label="Runs" value="3" trend={{ values: [1, 3, 2], label: "Trend" }} />);
    const line = screen.getByRole("img", { name: "Trend" });
    expect(line.querySelector("path")?.getAttribute("d")).toMatch(/^M[\d. ]+(H[\d.]+V[\d.]+)+H[\d.]+$/);
    expect(line.querySelector("circle")?.getAttribute("class")).not.toMatch(/animate/);
  });
});
