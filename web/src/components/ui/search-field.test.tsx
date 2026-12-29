import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SearchField } from "./search-field";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const wait = (ms: number) => act(() => vi.advanceTimersByTime(ms));
const box = () => screen.getByRole("searchbox", { name: "Search the models" });

describe("SearchField", () => {
  it("reports the typed text once the typing settles, with a spinner until then", () => {
    const onSearch = vi.fn();
    render(<SearchField label="Search the models" value="" onSearch={onSearch} placeholder="Search" />);
    expect(screen.queryByRole("status")).toBeNull();
    fireEvent.change(box(), { target: { value: "g" } });
    fireEvent.change(box(), { target: { value: "gpt" } });
    expect(screen.getByRole("status")).toHaveTextContent("Searching…");
    wait(249);
    expect(onSearch).not.toHaveBeenCalled();
    wait(1);
    expect(onSearch.mock.calls).toEqual([["gpt"]]);
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("shows the spinner while the caller's search runs", () => {
    const { rerender } = render(<SearchField label="Search the models" value="gpt" onSearch={() => undefined} searching />);
    expect(screen.getByRole("status")).toHaveTextContent("Searching…");
    expect(box()).toHaveAttribute("aria-busy", "true");
    rerender(<SearchField label="Search the models" value="gpt" onSearch={() => undefined} />);
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("clears with its button: at once, the focus back in the field", () => {
    const onSearch = vi.fn();
    render(<SearchField label="Search the models" value="" onSearch={onSearch} />);
    expect(screen.queryByRole("button", { name: "Clear the search" })).toBeNull();
    fireEvent.change(box(), { target: { value: "gpt" } });
    wait(250);
    fireEvent.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(box()).toHaveValue("");
    expect(box()).toHaveFocus();
    expect(onSearch.mock.calls).toEqual([["gpt"], [""]]);
    expect(screen.queryByRole("button", { name: "Clear the search" })).toBeNull();
    wait(1000);
    expect(onSearch).toHaveBeenCalledTimes(2);
  });

  it("clears on Esc, which then stops there; on an empty field Esc and the other keys reach onKeyDown", () => {
    const onSearch = vi.fn();
    const onKeyDown = vi.fn();
    const onWindowKey = vi.fn();
    window.addEventListener("keydown", onWindowKey);
    try {
      render(<SearchField label="Search the models" value="" onSearch={onSearch} onKeyDown={(event) => onKeyDown(event.key)} />);
      fireEvent.change(box(), { target: { value: "gp" } });
      fireEvent.keyDown(box(), { key: "Escape" });
      expect(box()).toHaveValue("");
      expect(onKeyDown).not.toHaveBeenCalled();
      expect(onWindowKey).not.toHaveBeenCalled(); // a dialog around it stays open
      wait(1000);
      expect(onSearch).not.toHaveBeenCalled(); // nothing had been reported: the pending query is dropped
      fireEvent.keyDown(box(), { key: "Escape" });
      fireEvent.keyDown(box(), { key: "ArrowDown" });
      expect(onKeyDown.mock.calls).toEqual([["Escape"], ["ArrowDown"]]);
    } finally {
      window.removeEventListener("keydown", onWindowKey);
    }
  });

  it("takes the caller's query when it changes from outside, but keeps what was typed after the query it sent", () => {
    function Harness() {
      const [query, setQuery] = useState("");
      return (
        <>
          {/* the caller takes the query late, after another key */}
          <SearchField label="Search the models" value={query} onSearch={(next) => setTimeout(() => setQuery(next), 100)} />
          <p data-testid="query">{query}</p>
          <button type="button" onClick={() => setQuery("claude")}>
            another role
          </button>
        </>
      );
    }
    render(<Harness />);
    fireEvent.change(box(), { target: { value: "gp" } });
    wait(250);
    fireEvent.change(box(), { target: { value: "gpt" } });
    wait(100);
    expect(screen.getByTestId("query")).toHaveTextContent("gp");
    expect(box()).toHaveValue("gpt");
    wait(350);
    expect(screen.getByTestId("query")).toHaveTextContent("gpt");
    fireEvent.click(screen.getByRole("button", { name: "another role" }));
    expect(box()).toHaveValue("claude");
    expect(screen.queryByRole("status")).toBeNull();
  });
});
