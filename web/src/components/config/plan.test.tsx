import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";

import { plan } from "@/test-config";

import { PlanView } from "./plan";

// Each harness's section is named by its id, the one for runs that name none marked first, then each other the configuration holds.
it("shows each other harness's section after the marked one", () => {
  const other = { id: "claude-code", state: "new" as const, dir: "/etc/abox/claude-code", lines: ["add settings.json"], diff: [], more: 0, problems: [] };
  render(<PlanView plan={plan({ harnesses: [other] })} />);
  const titles = screen.getAllByRole("heading").map((h) => h.textContent);
  expect(titles).toContain("opencode's configuration (runs that name no harness)");
  expect(titles).not.toContain("Harness configuration");
  expect(titles.indexOf("claude-code's configuration")).toBeGreaterThan(titles.indexOf("opencode's configuration (runs that name no harness)"));
  expect(screen.getByRole("list", { name: "claude-code's files that change" })).toHaveTextContent("add settings.json");
});

// A plan with one harness has its one section; a box with none keeps the plain title.
it("shows one harness section without others", () => {
  render(<PlanView plan={plan()} />);
  expect(screen.getAllByRole("heading").filter((h) => /configuration( \(runs that name no harness\))?$/.test(h.textContent ?? ""))).toHaveLength(1);
});

it("titles a plan with no harness plainly", () => {
  render(<PlanView plan={plan({ harness: { id: "", state: "", dir: "", lines: [], diff: [], more: 0, problems: [] } })} />);
  expect(screen.getAllByRole("heading").map((h) => h.textContent)).toContain("Harness configuration");
});
