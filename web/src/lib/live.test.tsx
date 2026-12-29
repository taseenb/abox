import { focusManager, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { POLL_MS, pollOptions, useNow } from "./live";

afterEach(() => focusManager.setFocused(undefined));

describe("pollOptions", () => {
  it("reads every 5 seconds while the tab is visible, and not at all while it is hidden", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let reads = 0;
      function Polled() {
        useQuery({ queryKey: ["polled"], queryFn: () => ++reads, ...pollOptions });
        return null;
      }
      render(
        <QueryClientProvider client={new QueryClient()}>
          <Polled />
        </QueryClientProvider>,
      );
      await vi.advanceTimersByTimeAsync(POLL_MS * 2 + 100);
      expect(POLL_MS).toBe(5000);
      expect(reads).toBe(3);
      act(() => focusManager.setFocused(false)); // what a hidden tab's visibilitychange tells TanStack
      await vi.advanceTimersByTimeAsync(POLL_MS * 6);
      expect(reads).toBe(3);
    } finally {
      vi.useRealTimers();
    }
  });

  it("is set nowhere to keep polling in a hidden tab", () => {
    const sources = import.meta.glob(["../**/*.{ts,tsx}", "!../**/*.test.{ts,tsx}"], { query: "?raw", import: "default", eager: true });
    expect(Object.keys(sources).length).toBeGreaterThan(50);
    expect(Object.entries(sources).filter(([, text]) => String(text).includes("refetchIntervalInBackground")).map(([path]) => path)).toEqual([]);
  });
});

describe("useNow", () => {
  it("ticks", () => {
    vi.useFakeTimers({ now: new Date("2026-11-10T12:00:00Z") });
    try {
      function Clock() {
        return <p>{new Date(useNow(1000)).toISOString()}</p>;
      }
      render(<Clock />);
      expect(screen.getByText("2026-11-10T12:00:00.000Z")).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(3000);
      });
      expect(screen.getByText("2026-11-10T12:00:03.000Z")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
