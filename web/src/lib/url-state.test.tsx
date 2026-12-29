import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { RouterProvider, useLocation } from "./router";
import { buildQuery, parseQuery, useUrlState } from "./url-state";

const DEFAULTS = { repo: "", outcome: "", sort: "-started" } as const;

describe("parseQuery", () => {
  it("fills what is missing or empty from the defaults and ignores unknown keys", () => {
    expect(parseQuery("", DEFAULTS)).toEqual({ repo: "", outcome: "", sort: "-started" });
    expect(parseQuery("?repo=acme%2Fapi&sort=cost&evil=1&outcome=", DEFAULTS)).toEqual({ repo: "acme/api", outcome: "", sort: "cost" });
  });
  it("takes the first of a repeated key", () => {
    expect(parseQuery("?repo=a&repo=b", DEFAULTS).repo).toBe("a");
  });
});

describe("buildQuery", () => {
  it("leaves out defaults and empty values, keeps the key order of the defaults, and encodes", () => {
    expect(buildQuery({ repo: "", outcome: "", sort: "-started" }, DEFAULTS)).toBe("");
    expect(buildQuery({ sort: "cost", outcome: "blocked", repo: "acme/api" }, DEFAULTS)).toBe("?repo=acme%2Fapi&outcome=blocked&sort=cost");
  });
  it("round-trips through parseQuery", () => {
    const state = { repo: "a b&c", outcome: "delivered", sort: "-duration" };
    expect(parseQuery(buildQuery(state, DEFAULTS), DEFAULTS)).toEqual(state);
  });
});

function Probe() {
  const [state, set] = useUrlState(DEFAULTS);
  const { pathname, search } = useLocation();
  return (
    <div>
      <p data-testid="state">{JSON.stringify(state)}</p>
      <p data-testid="url">{`${pathname}${search}`}</p>
      <button onClick={() => set({ outcome: "blocked" })}>blocked</button>
      <button onClick={() => set({ repo: "x" }, { replace: true })}>repo</button>
      <button onClick={() => set({ outcome: "", sort: "-started" })}>reset</button>
    </div>
  );
}

describe("useUrlState", () => {
  it("reads the URL, writes patches back as a query and keeps the path", () => {
    window.history.replaceState(null, "", "/runs?sort=cost");
    render(
      <RouterProvider>
        <Probe />
      </RouterProvider>,
    );
    expect(screen.getByTestId("state")).toHaveTextContent('"sort":"cost"');
    fireEvent.click(screen.getByText("blocked"));
    expect(screen.getByTestId("url")).toHaveTextContent("/runs?outcome=blocked&sort=cost");
    fireEvent.click(screen.getByText("reset"));
    expect(screen.getByTestId("url")).toHaveTextContent("/runs");
  });
  it("pushes by default and replaces on request", () => {
    window.history.replaceState(null, "", "/runs");
    render(
      <RouterProvider>
        <Probe />
      </RouterProvider>,
    );
    const start = window.history.length;
    fireEvent.click(screen.getByText("blocked"));
    expect(window.history.length).toBe(start + 1);
    fireEvent.click(screen.getByText("repo"));
    expect(window.history.length).toBe(start + 1);
    expect(screen.getByTestId("url")).toHaveTextContent("/runs?repo=x&outcome=blocked");
  });
});
