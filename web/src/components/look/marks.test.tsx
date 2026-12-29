import { render } from "@testing-library/react";
import { expect, it } from "vitest";

import { AgentSquare } from "./marks";

it("draws a role's square in its neon with a hairline of its colour, as the figures do; a spare in its colour", () => {
  const styleOf = (role: "lead" | "spare1") => render(<AgentSquare role={role} />).container.querySelector("[style]")?.getAttribute("style");
  expect(styleOf("lead")).toContain("background-color: var(--neon-lead, var(--agent-lead)); border-color: var(--agent-lead)");
  expect(styleOf("spare1")).toContain("var(--neon-spare1, var(--agent-spare1))");
});
