import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";

import { useCursorRows } from "./cursor";

interface Page {
  rows: number[];
  next: string | null;
}

const wrapper = (client: QueryClient) =>
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  };

/** A page that takes a moment: a zero-latency fake would hide a loop that needs a round trip. */
const later = <T,>(value: () => T): Promise<T> => new Promise((resolve, reject) => setTimeout(() => { try { resolve(value()); } catch (error) { reject(error); } }, 15));

describe("useCursorRows with loadAll", () => {
  it("follows the cursor to the last page", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const pages: Record<string, Page> = { first: { rows: [1, 2], next: "a" }, a: { rows: [3], next: "b" }, b: { rows: [4], next: null } };
    const { result } = renderHook(
      () => useCursorRows<number, Page>({ queryKey: ["follow"], fetchPage: (cursor) => later(() => pages[cursor ?? "first"] as Page), items: (page) => page.rows, loadAll: true }),
      { wrapper: wrapper(client) },
    );
    await waitFor(() => expect(result.current.rows).toEqual([1, 2, 3, 4]));
    expect(result.current.hasMore).toBe(false);
  });

  it("does not ask again at once for a next page that failed (a box that is down is asked about every poll, not in a loop)", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    let calls = 0;
    const { result } = renderHook(
      () =>
        useCursorRows<number, Page>({
          queryKey: ["failing"],
          fetchPage: (cursor) =>
            later(() => {
              calls += 1;
              if (cursor === undefined) return { rows: [1], next: "a" };
              throw new Error("the box is not reachable");
            }),
          items: (page) => page.rows,
          loadAll: true,
        }),
      { wrapper: wrapper(client) },
    );
    await waitFor(() => expect(result.current.error).not.toBeNull());
    const settled = calls;
    await new Promise((resolve) => setTimeout(resolve, 400)); // dozens of round trips at 15 ms, were it looping
    expect(calls).toBe(settled);
    expect(settled).toBe(2); // the first page, and the one next page that failed
    expect(result.current.rows).toEqual([1]); // what was loaded stays on screen
  });

  it("follows again once a read succeeds", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    let down = true;
    const { result } = renderHook(
      () =>
        useCursorRows<number, Page>({
          queryKey: ["recovers"],
          fetchPage: (cursor) =>
            later(() => {
              if (cursor === undefined) return { rows: [1], next: "a" };
              if (down) throw new Error("the box is not reachable");
              return { rows: [2], next: null };
            }),
          items: (page) => page.rows,
          loadAll: true,
        }),
      { wrapper: wrapper(client) },
    );
    await waitFor(() => expect(result.current.error).not.toBeNull());
    down = false;
    result.current.refetch(); // what the poll does
    await waitFor(() => expect(result.current.rows).toEqual([1, 2]));
    expect(result.current.error).toBeNull();
  });
});
