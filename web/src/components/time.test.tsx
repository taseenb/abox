import { act, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { NowProvider, Time } from "./time";

describe("Time", () => {
  it("shows a relative time, keeps the ISO time and a full date as the title", () => {
    vi.useFakeTimers({ now: new Date("2026-11-10T12:00:00Z") });
    try {
      render(
        <NowProvider ms={1000}>
          <Time value="2026-11-10T11:58:00Z" />
        </NowProvider>,
      );
      const element = screen.getByText(/\bago\b/); // the wording follows the machine's locale ("2 min. ago", "2 min ago")
      expect(element.tagName).toBe("TIME");
      expect(element).toHaveAttribute("datetime", "2026-11-10T11:58:00Z");
      expect(element.getAttribute("title")).toMatch(/2026/);
      expect(element).toHaveTextContent(/^2 min/);
      act(() => {
        vi.advanceTimersByTime(120_000);
      });
      expect(element).toHaveTextContent(/^4 min/);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows a dash for no time", () => {
    render(<Time value={null} />);
    expect(screen.getByText("—")).toBeInTheDocument();
  });
});
