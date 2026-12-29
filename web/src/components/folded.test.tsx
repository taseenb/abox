import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Folded } from "./folded";

const LONG = `${"a long line of output ".repeat(12)}\nsecond line with the word needle in it\nthird line`;

describe("Folded", () => {
  it("keeps a short value inline, with no fold", () => {
    const { container } = render(<Folded text="ok 12 tests" />);
    expect(container.querySelector("details")).toBeNull();
    expect(container).toHaveTextContent("ok 12 tests");
  });

  it("folds a long or multi-line value, closed", () => {
    const { container } = render(<Folded text={LONG} />);
    const details = container.querySelector("details") as HTMLDetailsElement;
    expect(details).not.toBeNull();
    expect(details.open).toBe(false);
    expect(container.querySelector("summary")).toHaveTextContent(/characters$/);
  });

  it("opens a folded value that holds a match, so the match is on screen, and marks it", () => {
    const { container } = render(<Folded text={LONG} query="needle" />);
    expect((container.querySelector("details") as HTMLDetailsElement).open).toBe(true);
    expect(Array.from(container.querySelectorAll("mark")).map((mark) => mark.textContent)).toContain("needle");
  });

  it("leaves a folded value closed when the query is not in it", () => {
    const { container } = render(<Folded text={LONG} query="absent" />);
    expect((container.querySelector("details") as HTMLDetailsElement).open).toBe(false);
  });
});
