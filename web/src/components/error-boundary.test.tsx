import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { chunkFailed, ErrorBoundary } from "./error-boundary";

function Bomb({ explode }: { explode: boolean }) {
  if (explode) throw new Error("kaboom");
  return <p>fine</p>;
}

describe("ErrorBoundary", () => {
  it("shows the failure instead of a blank page, and clears it when the page changes", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    function Host() {
      const [path, setPath] = useState("/a");
      return (
        <>
          <button onClick={() => setPath("/b")}>go</button>
          <ErrorBoundary resetKey={path}>
            <Bomb explode={path === "/a"} />
          </ErrorBoundary>
        </>
      );
    }
    render(<Host />);
    expect(screen.getByRole("alert")).toHaveTextContent("This page could not be shown");
    expect(screen.getByRole("alert")).toHaveTextContent("kaboom");
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
    fireEvent.click(screen.getByText("go"));
    expect(screen.getByText("fine")).toBeInTheDocument();
  });

  it("says a page whose code could not be fetched needs a reload (a build replaced since the tab opened)", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    function Missing(): never {
      throw new TypeError("Failed to fetch dynamically imported module: http://127.0.0.1:49381/assets/config-repos-OLD.js");
    }
    render(
      <ErrorBoundary resetKey="/config/repos">
        <Missing />
      </ErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("This page could not be loaded");
    expect(screen.getByRole("alert")).toHaveTextContent("The box's web UI may have changed since this tab opened. Reload the page to get the new version.");
    expect(screen.getByRole("alert")).not.toHaveTextContent("This page only reads");
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });

  it("knows the browsers' words for a module that did not load", () => {
    expect(chunkFailed(new TypeError("Failed to fetch dynamically imported module: /assets/a.js"))).toBe(true);
    expect(chunkFailed(new TypeError("error loading dynamically imported module: /assets/a.js"))).toBe(true);
    expect(chunkFailed(new TypeError("Importing a module script failed."))).toBe(true);
    expect(chunkFailed(new Error("kaboom"))).toBe(false);
  });
});
