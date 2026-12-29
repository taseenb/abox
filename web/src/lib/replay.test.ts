import type { Event } from "@brand/atlas/tape.ts";
import { describe, expect, it } from "vitest";

import { clockWords, eventWords, partWords, told } from "./replay";

const draft = (ref: string) => ({ change: { ref, what: "draft" as const, branch: null, commits: null } });
const said = (event: Partial<Event> & { stage: Event["stage"] }) => eventWords({ at: 0, ...event } as Event, { thread: "issue", threads: "issues", change: "pull request", changes: "pull requests", short: "PR" })?.text ?? null;

describe("the words of a replay", () => {
  it("say each event plainly, in the words of the repo host", () => {
    expect(said({ stage: "agent", role: "triage", state: "active" })).toBe("Triager starts");
    expect(said({ stage: "look", role: "builder", path: "src/a.ts" })).toBe("Builder on src/a.ts");
    expect(said({ stage: "review", verdict: "approved" })).toBe("The reviewer approves the change");
    expect(said({ stage: "review", verdict: "changes_requested" })).toBe("The reviewer asks for changes");
    expect(["now", "ok", "skipped", "failed"].map((state) => said({ stage: "step", name: "scan", state } as Event))).toEqual(["Secret scan started", "Secret scan passed", "Secret scan skipped", "Secret scan failed"]);
    expect(said({ stage: "step", name: "push", state: "ok" })).toBe("Push done");
    expect(said({ stage: "build_waiting", reason: "for your answer" })).toBe("The run waits for your answer");
    expect(said({ stage: "delivery", changes: [draft("#9")] })).toBe("Pull request #9");
    expect(said({ stage: "delivery", changes: [draft("#9"), draft("#4")] })).toBe("Pull requests #9, #4");
    expect(said({ stage: "delivery", changes: [{ change: { ...draft("#7").change, what: "answer" } }] })).toBe("The answer is posted");
    expect(said({ stage: "blocked", reason: "tests failed", class: "tests" })).toBe("Blocked: tests failed");
    expect(said({ stage: "run_finished", verdict: "change-merged" })).toBe("The run ends: pull request merged");
  });

  it("leave out what says nothing: a lead that waits, a review with no verdict, one file of many", () => {
    expect(said({ stage: "agent", role: "lead", state: "idle" })).toBeNull();
    expect(said({ stage: "review", verdict: null })).toBeNull();
    expect(said({ stage: "file", path: "a", how: "edited", added: 1, removed: 0 })).toBeNull();
  });

  it("name a phase only where no agent is known", () => {
    const [starts, phase, agent] = [{ stage: "run_started" }, { stage: "triage_started" }, { stage: "agent", role: "triage", state: "active" }].map((event) => ({ event: { at: 0, ...event } as Event })) as [{ event: Event }, { event: Event }, { event: Event }];
    expect(told([starts, agent, phase]).map(({ text }) => text)).toEqual(["The run starts", "Triager starts"]);
    expect(told([starts, phase]).map(({ text }) => text)).toEqual(["The run starts", "Triage starts"]);
  });

  it("name who has the run, and a moment on its clock", () => {
    expect((["triage", "agentd", "waits", "none"] as const).map(partWords)).toEqual(["triager", "agentd", "waits", "no agent"]);
    expect([0, 67.9, 3727].map(clockWords)).toEqual(["0:00", "1:07", "1:02:07"]);
  });
});
