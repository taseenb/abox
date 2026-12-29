import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Spinner } from "./spinner";

describe("Spinner", () => {
  it("only decorates without a label: no status, hidden from assistive technology, a cell that blinks", () => {
    const { container } = render(<Spinner className="text-foreground" />);
    expect(screen.queryByRole("status")).toBeNull();
    const icon = container.querySelector("svg");
    expect(icon).toHaveAttribute("aria-hidden", "true");
    expect(icon).toHaveClass("size-4", "text-foreground");
    // one cell that comes on and goes off, no Lucide circle
    expect(icon?.querySelectorAll(".animate-cell")).toHaveLength(1);
    expect(container.querySelector(".lucide, .animate-spin")).toBeNull();
  });

  it("is a status with its label read out, and shows the label only when asked", () => {
    const { rerender } = render(<Spinner label="Searching…" size="sm" />);
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("Searching…");
    expect(screen.getByText("Searching…")).toHaveClass("sr-only");
    expect(status.querySelector("svg")).toHaveClass("size-3.5");
    rerender(<Spinner label="Loading…" showLabel />);
    expect(screen.getByText("Loading…")).not.toHaveClass("sr-only");
  });
});
