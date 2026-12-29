import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Link, matchPath, navigateTo, Redirect, RouterProvider, Routes, useLocation, useParams, type RouteDef } from "./router";

describe("matchPath", () => {
  it("matches static paths exactly and ignores a trailing slash", () => {
    expect(matchPath("/runs", "/runs")).toEqual({});
    expect(matchPath("/runs", "/runs/")).toEqual({});
    expect(matchPath("/", "/")).toEqual({});
    expect(matchPath("/runs", "/search")).toBeNull();
    expect(matchPath("/runs", "/runs/abc")).toBeNull();
  });
  it("reads and decodes parameters", () => {
    expect(matchPath("/runs/:id", "/runs/2026-11-03T10-00Z%2F7")).toEqual({ id: "2026-11-03T10-00Z/7" });
    expect(matchPath("/runs/:id", "/runs")).toBeNull();
    expect(matchPath("/a/:x/b/:y", "/a/1/b/2")).toEqual({ x: "1", y: "2" });
  });
  it("does not throw on a broken escape", () => {
    expect(matchPath("/runs/:id", "/runs/%E0%A4%A")).toBeNull();
  });
});

function Where() {
  const loc = useLocation();
  return (
    <>
      <p data-testid="where">{`${loc.pathname}${loc.search}${loc.hash}`}</p>
      <p data-testid="state">{loc.state ?? "no state"}</p>
    </>
  );
}
function Run() {
  const { id } = useParams();
  return <p>run {id}</p>;
}
function Go() {
  return (
    <>
      <button onClick={() => navigateTo("/runs/9?x=1")}>push</button>
      <button onClick={() => navigateTo("/search", { replace: true })}>replace</button>
      <button onClick={() => navigateTo("/search", { replace: true, state: "marked" })}>mark</button>
    </>
  );
}
const ROUTES: RouteDef[] = [
  { path: "/", element: <p>home</p> },
  { path: "/runs", element: <p>runs</p> },
  { path: "/runs/:id", element: <Run /> },
];
const app = (
  <RouterProvider>
    <Where />
    <Go />
    <Link to="/runs">to runs</Link>
    <Link to="/runs/5?a=b" className="x">
      to run 5
    </Link>
    <Routes routes={ROUTES} fallback={<p>missing</p>} />
  </RouterProvider>
);

describe("the router", () => {
  it("renders the route of the current URL and the fallback for an unknown one", () => {
    window.history.replaceState(null, "", "/runs/42");
    const first = render(app);
    expect(screen.getByText("run 42")).toBeInTheDocument();
    first.unmount();
    window.history.replaceState(null, "", "/nowhere");
    render(app);
    expect(screen.getByText("missing")).toBeInTheDocument();
  });

  it("follows a Link without reloading, keeps href for new tabs, and pushes history", () => {
    render(app);
    const link = screen.getByRole("link", { name: "to runs" });
    expect(link).toHaveAttribute("href", "/runs");
    const before = window.history.length;
    fireEvent.click(link);
    expect(screen.getByText("runs")).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/runs");
    expect(window.history.length).toBe(before + 1);
  });

  it("leaves modified clicks to the browser and takes a plain one", () => {
    const seen: boolean[] = [];
    const spy = (event: Event) => {
      seen.push(event.defaultPrevented);
      event.preventDefault();
    };
    document.addEventListener("click", spy);
    try {
      render(app);
      const link = screen.getByRole("link", { name: "to runs" });
      fireEvent.click(link, { ctrlKey: true });
      fireEvent.click(link, { metaKey: true });
      fireEvent.click(link, { shiftKey: true });
      fireEvent.click(link, { button: 1 });
      expect(seen).toEqual([false, false, false, false]);
      expect(screen.getByTestId("where")).toHaveTextContent("/");
      fireEvent.click(link);
      expect(seen[4]).toBe(true);
      expect(screen.getByTestId("where")).toHaveTextContent("/runs");
    } finally {
      document.removeEventListener("click", spy);
    }
  });

  it("navigates in code, with query and with replace", () => {
    render(app);
    fireEvent.click(screen.getByText("push"));
    expect(screen.getByText("run 9")).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/runs/9?x=1");
    const length = window.history.length;
    fireEvent.click(screen.getByText("replace"));
    expect(screen.getByTestId("where")).toHaveTextContent("/search");
    expect(window.history.length).toBe(length);
  });

  it("gives the entry's state, set only by the page's own navigation, and drops it with the next", () => {
    window.history.replaceState(null, "", "/");
    render(app);
    expect(screen.getByTestId("state")).toHaveTextContent("no state");
    fireEvent.click(screen.getByText("replace"));
    // the same href with a state is still a navigation: it marks the entry
    fireEvent.click(screen.getByText("mark"));
    expect(screen.getByTestId("where")).toHaveTextContent("/search");
    expect(screen.getByTestId("state")).toHaveTextContent("marked");
    expect(window.history.state).toBe("marked");
    fireEvent.click(screen.getByText("replace"));
    expect(screen.getByTestId("state")).toHaveTextContent("no state");
  });

  it("follows the back button (popstate)", async () => {
    render(app);
    fireEvent.click(screen.getByText("push"));
    expect(screen.getByText("run 9")).toBeInTheDocument();
    window.history.back(); // jsdom traverses history asynchronously and then fires popstate
    await waitFor(() => expect(screen.getByText("home")).toBeInTheDocument());
    expect(screen.getByTestId("where")).toHaveTextContent("/");
  });

  it("redirects in place, replacing the entry", () => {
    window.history.replaceState(null, "", "/old");
    const length = window.history.length;
    render(
      <RouterProvider>
        <Where />
        <Routes routes={[{ path: "/old", element: <Redirect to="/runs" /> }, { path: "/runs", element: <p>runs</p> }]} fallback={null} />
      </RouterProvider>,
    );
    expect(screen.getByText("runs")).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/runs");
    expect(window.history.length).toBe(length);
  });

  it("marks the link of the current page", () => {
    window.history.replaceState(null, "", "/runs");
    render(app);
    expect(screen.getByRole("link", { name: "to runs" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "to run 5" })).not.toHaveAttribute("aria-current");
  });
});
