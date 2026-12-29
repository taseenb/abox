import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { ApiFailure } from "@/lib/api";

import { appliedButFailed, OpFailure } from "./op-failure";

describe("OpFailure", () => {
  it("titles an apply that failed only in extensions with the box's sentence and keeps the error below it", () => {
    const error = new ApiFailure("http", "extension hello: the unit failed", 502, undefined, undefined, "failed", undefined, ["hello"]);
    render(<OpFailure error={error} />);
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("The configuration was applied, but extension hello failed");
    expect(alert.textContent).toContain("Extension hello: the unit failed.");
    expect(alert.textContent).not.toContain("The box could not do this");
  });

  it("keeps its title for any other failure", () => {
    render(<OpFailure error={new ApiFailure("http", "disk full", 502, undefined, undefined, "failed")} />);
    expect(screen.getByRole("alert").textContent).toContain("The box could not do this");
  });

  it("names several extensions as the CLI does", () => {
    expect(appliedButFailed(["a", "b"])).toBe("The configuration was applied, but extensions a, b failed");
  });
});
