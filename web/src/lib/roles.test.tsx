import type { TrailRecord } from "@api/types";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { TrailRow } from "@/components/trail-rows";

import { agentName, roleName } from "./roles";

describe("roleName", () => {
  it("names a role by its brand name and any other id as itself, the prototype's keys included", () => {
    expect(roleName("triage")).toBe("triager");
    expect(roleName("my-agent")).toBe("my-agent");
    expect(roleName("__proto__")).toBe("__proto__");
    expect(roleName("constructor")).toBe("constructor");
    expect(roleName("toString")).toBe("toString");
    expect(agentName("__proto__")).toBe("__proto__");
  });

  it("shows a trail row whose agent is a prototype's key", () => {
    for (const agent of ["__proto__", "constructor"]) {
      const record: TrailRecord = { v: 1, ts: "2026-11-10T10:00:00Z", run_id: "r", thread: "a/b#1", repo: "a/b", session: "ses_1", parent: null, agent, n: 1, kind: "assistant" };
      const { unmount } = render(<TrailRow record={record} start="2026-11-10T10:00:00Z" />);
      expect(screen.getByTitle("ses_1")).toHaveTextContent(agent);
      unmount();
    }
  });
});
