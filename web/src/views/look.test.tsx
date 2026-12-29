import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { PALETTE } from "@/look/tokens";
import { renderView } from "@/test-render";

import { DEMO_RUNS, LookPage } from "./look";

describe("LookPage", () => {
  it("shows both themes, each in its own panel, with every token's value", () => {
    renderView(<LookPage />, "/look");
    expect(screen.getByRole("heading", { level: 1, name: "Look" })).toBeInTheDocument();
    for (const theme of ["dark", "light"] as const) {
      const panel = screen.getByRole("region", { name: theme === "dark" ? "Dark" : "Light" });
      expect(panel).toHaveClass(theme);
      for (const key of ["bg", "surface", "raised", "line", "edge", "muted", "ink", "focus", "ok", "warn", "error"] as const) {
        expect(within(panel).getAllByText(PALETTE[theme][key]).length).toBeGreaterThan(0);
      }
      expect(within(panel).getByText(PALETTE[theme]["agent-builder"]).closest("li")).toHaveTextContent("builder");
      expect(within(panel).getAllByRole("img", { name: /^4 runs in flight, 1 waiting\./ }).map((figure) => figure.dataset.figure)).toEqual(["corner", "above"]);
      expect(within(panel).getByRole("list", { name: "The agents of acme/api#57" }).children).toHaveLength(DEMO_RUNS[1]?.agents.length ?? -1);
      expect(within(panel).getByRole("button", { name: "Stop" })).toBeInTheDocument();
    }
  });

  it("states the motion budget from the tokens", () => {
    renderView(<LookPage />, "/look");
    expect(screen.getByText(/a breath every 3\.2 s, at most 30 frames a second/)).toBeInTheDocument();
  });
});
