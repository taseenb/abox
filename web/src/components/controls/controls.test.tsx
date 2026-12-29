import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { RunRow } from "@api/types";

import { runDetail, runRow, taskDetail, TRAIL_STATE } from "@/test-data";
import { BoxInfoContext } from "@/lib/box";
import { renderRoute, renderView } from "@/test-render";
import { fakeApi, HEALTH, json } from "@/test-server";
import { RunDetailPage } from "@/views/run-detail";

import { approveBudget } from "./approve-controls";
import { skippedLine, StandbySwitch, standbyFor } from "./standby-switch";
import { controlsOf, TaskControls } from "./task-controls";
import { RunActions } from "./run-actions";

afterEach(() => vi.useRealTimers());

interface Write {
  path: string;
  body: unknown;
}
function recorder() {
  const writes: Write[] = [];
  const record = (url: URL, init: RequestInit) => {
    writes.push({
      path: url.pathname,
      body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
    });
  };
  return { writes, record };
}

const answered = (answer: "accepted" | "queued", why: string) => ({
  id: "a".repeat(16),
  ok: true,
  result: { answer, why, task: { key: "github:acme/api#7", source: "github", thread: "acme/api#7", repo: "acme/api", state: "cancelled" } },
});
const STOPPED = "The run was stopped.";
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const BUSY = "agentd is busy. It acts on this at its next tick, unless it restarts first.";
const QUEUED_OFF = "agentd is busy and skips the backlog at its next tick, so standby stays on. Press Skip again in a moment.";

describe("StandbySwitch", () => {
  it("turns standby on then shows it", async () => {
    let paused = false;
    const { writes, record } = recorder();
    fakeApi({
      "/api/health": () => json(200, { ...HEALTH, paused }),
      "/api/ops/standby.on": (url, init) => {
        record(url, init);
        paused = true;
        return json(200, { id: "a".repeat(16), ok: true, result: { standby: true, file: "/etc/abox/STANDBY" } });
      },
    });
    renderView(<StandbySwitch />);
    fireEvent.click(await screen.findByRole("button", { name: "Turn standby on" }));
    expect(await screen.findByText("On standby")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Turn standby off" })).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/standby.on", body: {} }]);
  });

  it("turns standby off, without asking first, under an hour on standby", async () => {
    let paused = true;
    const { writes, record } = recorder();
    fakeApi({
      "/api/health": () => json(200, { ...HEALTH, paused, ...(paused ? { standby_since: ago(10 * 60_000) } : {}) }),
      "/api/ops/standby.off": (url, init) => {
        record(url, init);
        paused = false;
        return json(200, { id: "a".repeat(16), ok: true, result: { standby: false, file: "/etc/abox/STANDBY" } });
      },
    });
    renderView(<StandbySwitch />);
    expect(await screen.findByText("On standby")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Turn standby off" }));
    expect(await screen.findByRole("button", { name: "Turn standby on" })).toBeInTheDocument();
    expect(screen.queryByText("On standby")).not.toBeInTheDocument();
    expect(writes.map((write) => write.path)).toEqual(["/api/ops/standby.off"]);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  describe("past an hour on standby", () => {
    const SKIPPED = { answer: "done", skipped: [{ source: "github", at: "2026-12-20T01:00:00Z" }] };
    /** A box on standby for 5 h, which answers sources.skip with `skipAnswer` and records every write. */
    function onStandby(skipAnswer: () => Response = () => json(200, { id: "a".repeat(16), ok: true, result: SKIPPED })) {
      let paused = true;
      const since = ago(5 * 3_600_000 + 60_000);
      const { writes, record } = recorder();
      fakeApi({
        "/api/health": () => json(200, { ...HEALTH, paused, ...(paused ? { standby_since: since } : {}) }),
        "/api/ops/sources.skip": (url, init) => (record(url, init), skipAnswer()),
        "/api/ops/standby.off": (url, init) => {
          record(url, init);
          paused = false;
          return json(200, { id: "a".repeat(16), ok: true, result: { standby: false, file: "/etc/abox/STANDBY", since } });
        },
      });
      renderView(<StandbySwitch />);
      return writes;
    }
    async function ask() {
      fireEvent.click(await screen.findByRole("button", { name: "Turn standby off" }));
      return screen.getByRole("dialog", { name: "Turn standby off?" });
    }

    it("asks to read or skip the comments made meanwhile, and Cancel changes nothing", async () => {
      const writes = onStandby();
      const dialog = await ask();
      expect(dialog).toHaveTextContent("The box was on standby for 5 h. Read the comments made meanwhile, or skip them?");
      expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
      fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByText("On standby")).toBeInTheDocument();
      expect(writes).toEqual([]);
    });

    it("Read turns standby off and nothing else", async () => {
      const writes = onStandby();
      fireEvent.click(within(await ask()).getByRole("button", { name: "Read" }));
      expect(await screen.findByRole("button", { name: "Turn standby on" })).toBeInTheDocument();
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(writes).toEqual([{ path: "/api/ops/standby.off", body: {} }]);
    });

    it("Skip skips the backlog, then turns standby off, and says what the skip did", async () => {
      const writes = onStandby();
      fireEvent.click(within(await ask()).getByRole("button", { name: "Skip" }));
      const done = await screen.findByRole("dialog", { name: "Standby is off" });
      expect(done).toHaveTextContent("Skipped the backlog: every source reads from now.");
      expect(screen.getByRole("button", { name: "Turn standby on" })).toBeInTheDocument();
      expect(writes).toEqual([
        { path: "/api/ops/sources.skip", body: {} },
        { path: "/api/ops/standby.off", body: {} },
      ]);
      fireEvent.click(within(done).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("a refused skip leaves standby on, and shows agentd's reason", async () => {
      const writes = onStandby(() => json(403, { id: "a".repeat(16), error: "agentd is not running", kind: "refused" }));
      const dialog = await ask();
      fireEvent.click(within(dialog).getByRole("button", { name: "Skip" }));
      expect(await within(dialog).findByText("Agentd is not running.")).toBeInTheDocument();
      expect(within(dialog).getByRole("button", { name: "Close" })).toBeInTheDocument();
      expect(writes.map((write) => write.path)).toEqual(["/api/ops/sources.skip"]);
      expect(screen.getByText("On standby")).toBeInTheDocument();
    });

    it("a skip agentd queues leaves standby on, says so, and Skip again skips again", async () => {
      let answer = "queued";
      const writes = onStandby(() => json(200, { id: "a".repeat(16), ok: true, result: answer === "queued" ? { answer, why: BUSY, skipped: [] } : SKIPPED }));
      const dialog = await ask();
      fireEvent.click(within(dialog).getByRole("button", { name: "Skip" }));
      expect(await within(dialog).findByText(QUEUED_OFF)).toBeInTheDocument();
      expect(writes.map((write) => write.path)).toEqual(["/api/ops/sources.skip"]);
      expect(screen.getByText("On standby")).toBeInTheDocument();
      answer = "done";
      fireEvent.click(within(dialog).getByRole("button", { name: "Skip" }));
      expect(await screen.findByRole("dialog", { name: "Standby is off" })).toHaveTextContent("Skipped the backlog: every source reads from now.");
      expect(writes.map((write) => write.path)).toEqual(["/api/ops/sources.skip", "/api/ops/sources.skip", "/api/ops/standby.off"]);
    });

    it("words the skip's answer as abox standby skip and off do, and the time as abox standby off does", () => {
      expect(skippedLine({ answer: "queued", skipped: [] })).toBe(QUEUED_OFF);
      expect(skippedLine({ answer: "done", skipped: [] })).toBe("No source has read anything yet: there is no backlog to skip.");
      expect(skippedLine({ answer: "done", skipped: [{ source: "github" }] })).toBe("Skipped the backlog: every source reads from now.");
      // one held back (its floor, a back-off) is named
      expect(skippedLine({ answer: "done", skipped: [{ source: "github", from: "2026-11-10T12:02:00.000Z" }, { source: "mail" }] })).toBe(
        "Skipped the backlog: every source reads from now; github (held back) is asked later and may read from then.",
      );
      expect(skippedLine({ answer: "done", skipped: [{ source: "github", from: "2026-11-10T12:02:00.000Z" }, { source: "mail", from: "2026-11-10T12:03:00.000Z" }] })).toBe(
        "Skipped the backlog: every source reads from now; github, mail (held back) are asked later and may read from then.",
      );
      expect(standbyFor(59 * 60_000 + 59_000)).toBe("59 min");
      expect(standbyFor(5 * 3_600_000 + 59 * 60_000)).toBe("5 h");
    });
  });

  it("shows the box's refusal in a dialog, closed by its button", async () => {
    fakeApi({ "/api/ops/standby.on": () => json(409, { id: "a".repeat(16), error: "another change of the box is in progress", kind: "conflict" }) });
    renderView(<StandbySwitch />);
    fireEvent.click(await screen.findByRole("button", { name: "Turn standby on" }));
    const dialog = await screen.findByRole("dialog", { name: "Could not turn standby on" });
    expect(within(dialog).getByText("Another change of the box is in progress.")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("offers a fresh link when the operation needs a fresh login", async () => {
    fakeApi({ "/api/ops/standby.on": () => json(403, { error: "fresh_login", detail: "this needs a login of the last 10 minutes. Run abox web to open a fresh link" }) });
    renderView(<StandbySwitch />);
    fireEvent.click(await screen.findByRole("button", { name: "Turn standby on" }));
    const dialog = await screen.findByRole("dialog", { name: "This needs a fresh login link" });
    expect(within(dialog).getByText("This needs a login of the last 10 minutes. Run abox web to open a fresh link.")).toBeInTheDocument();
    expect(within(dialog).getByText("abox web")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("offers a one-click fresh link through abox web's switch service when the link named one", async () => {
    const token = "t".repeat(43);
    fakeApi({ "/api/ops/standby.on": () => json(403, { error: "fresh_login", detail: "this needs a login of the last 10 minutes. Run abox web to open a fresh link" }) });
    const box = { box: "my-box", boxes: [{ name: "my-box", port: 49381 }], switch: { port: 50123, token }, name: "my-box" };
    renderView(
      <BoxInfoContext.Provider value={box}>
        <StandbySwitch />
      </BoxInfoContext.Provider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Turn standby on" }));
    const dialog = await screen.findByRole("dialog", { name: "This needs a fresh login link" });
    const link = within(dialog).getByRole("link", { name: "Log in again" });
    expect(link).toHaveAttribute("href", `http://127.0.0.1:50123/fresh/${token}/my-box`);
    expect(link).toHaveFocus();
    expect(within(dialog).getByText(/asks for it in the terminal where it runs/)).toBeInTheDocument();
  });

  it("shows nothing until the health answer says which way the switch is", () => {
    fakeApi({ "/api/health": () => json(500, { error: "health failed" }) });
    renderView(<StandbySwitch />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});

const actions = (run: Partial<RunRow>) => renderView(<RunActions run={runRow({ run_id: "run-1", thread: "acme/api#7", repo: "acme/api", ...run })} />);

describe("RunActions: stop", () => {
  it("asks first, naming the thread, and Cancel sends nothing", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.stop": (url, init) => (record(url, init), json(200, answered("accepted", STOPPED))) });
    actions({ outcome: "running" });
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    const dialog = screen.getByRole("dialog", { name: "Stop the run on acme/api#7?" });
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writes).toEqual([]);
  });

  it("sends the run's id once confirmed, then shows agentd's answer", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.stop": (url, init) => (record(url, init), json(200, answered("accepted", STOPPED))) });
    actions({ outcome: "running" });
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the run" }));
    expect(await screen.findByText(STOPPED)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.stop", body: { run: "run-1" } }]);
  });

  it("shows a refusal in the confirmation, which offers to try again", async () => {
    fakeApi({ "/api/ops/task.stop": () => json(403, { id: "a".repeat(16), error: "run-1 is not in flight. Run abox history to list the ended runs", kind: "refused" }) });
    actions({ outcome: "running" });
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the run" }));
    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByText("Run-1 is not in flight. Run abox history to list the ended runs.")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("polls an answer that takes longer than two seconds", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let polls = 0;
    fakeApi({
      "/api/ops/task.stop": () => json(202, { id: "c".repeat(16), state: "running" }),
      [`/api/ops/${"c".repeat(16)}`]: () => {
        polls += 1;
        return json(200, polls < 2 ? { id: "c".repeat(16), state: "running" } : { id: "c".repeat(16), state: "done", status: 200, answer: answered("accepted", STOPPED) });
      },
    });
    actions({ outcome: "running" });
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the run" }));
    expect(await screen.findByRole("button", { name: "Stopping…" })).toBeDisabled();
    await vi.advanceTimersByTimeAsync(2_500);
    expect(await screen.findByText(STOPPED)).toBeInTheDocument();
    expect(polls).toBe(2);
  });

  it("stops a run waiting to start, which is in flight too (the 0.8 close's parity review, P3)", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.stop": (url, init) => (record(url, init), json(200, answered("accepted", STOPPED))) });
    actions({ outcome: "waiting" });
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Stop the run on acme/api#7?" })).getByRole("button", { name: "Stop the run" }));
    expect(await screen.findByText(STOPPED)).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.stop", body: { run: "run-1" } }]);
  });

  it("is offered on a run in flight on its page", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: TRAIL_STATE }, { run_id: "run-1", outcome: "running" })), "/api/runs/run-1/trail": () => json(200, { records: [], next: null, trail: TRAIL_STATE }) });
    renderRoute("/runs/:runId", <RunDetailPage />, "/runs/run-1");
    expect(await screen.findByRole("button", { name: "Stop this run" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });
});

describe("RunActions: retry", () => {
  it("retries a blocked run once confirmed, and shows a queued answer", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.retry": (url, init) => (record(url, init), json(200, answered("queued", BUSY))) });
    actions({ outcome: "blocked", retried: false });
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    const dialog = screen.getByRole("dialog", { name: "Retry acme/api#7?" });
    expect(dialog).toHaveTextContent("agentd retries it on the box with a new run on this thread. The new run is a correction when abox's change is open, and is a new triage otherwise.");
    expect(dialog).not.toHaveTextContent("/abox retry");
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(BUSY)).toBeInTheDocument();
    expect(screen.getByText("Queued")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.retry", body: { run: "run-1" } }]);
  });

  it("is not offered for a run retried already, nor for one that did not block", () => {
    fakeApi({});
    const { unmount } = actions({ outcome: "blocked", retried: true });
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    unmount();
    actions({ outcome: "delivered" });
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("offers a fresh link instead of the confirmation for a stale login", async () => {
    fakeApi({ "/api/ops/task.retry": () => json(403, { error: "fresh_login", detail: "this needs a login of the last 10 minutes. Run abox web to open a fresh link" }) });
    actions({ outcome: "blocked", retried: false });
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("dialog", { name: "This needs a fresh login link" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });
});

describe("TaskControls: Approve", () => {
  const PLAN = { stage: "approval" as const, dir: "plans/7-v2", phases: [{ title: "Schema", done: 0, total: 2 }], estimate: 12 };

  it("is offered only on a task waiting for approval (its verbs hold go)", () => {
    fakeApi({});
    const { unmount } = renderView(<TaskControls task={taskDetail({ state: "working", verbs: ["message", "stop"] })} />);
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    unmount();
    renderView(<TaskControls task={taskDetail({ state: "waiting", on: "approval", verbs: ["message", "go", "stop"], message: undefined, plan: PLAN })} />);
    expect(screen.getByRole("button", { name: "Approve" })).toBeInTheDocument();
    expect(controlsOf({ state: "waiting", verbs: ["go"], message: undefined }).approve).toBe(true);
    expect(controlsOf({ state: "review", verbs: ["message"], message: "correct" }).approve).toBe(false);
    // a yes or a no is awaited: agentd refuses a pause, so the button is not shown
    expect(controlsOf({ state: "waiting", on: "confirm", verbs: ["stop"] }).pause).toBe(false);
    expect(controlsOf({ state: "waiting", on: "answers", verbs: ["message", "stop"], message: "answer" }).pause).toBe(true);
    // nor on a change that waits for approval to push
    expect(controlsOf({ state: "waiting", on: "push", verbs: ["message", "go", "stop"], message: "change" })).toMatchObject({ approve: true, stop: true, pause: false, steer: false, retry: false });
  });

  it("on a round of questions, go says it accepts the recommended answers, and asks task.go", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.go": (url, init) => (record(url, init), json(200, answered("accepted", "abox took the recommended answers and goes on with the task."))) });
    renderView(<TaskControls task={taskDetail({ state: "waiting", on: "answers", verbs: ["message", "go", "stop"], message: undefined })} />);
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Accept the recommended answers" }));
    const dialog = screen.getByRole("dialog", { name: "Accept the recommended answers on acme/api#7?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Accept" }));
    expect(await screen.findByText("abox took the recommended answers and goes on with the task.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.go", body: { task: "github:acme/api#7" } }]);
  });

  it("approves with a budget from 1 to 500 and the gates, and refuses a budget out of range", async () => {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.go": (url, init) => (record(url, init), json(200, answered("accepted", "Approved. Phase 1 starts."))) });
    renderView(<TaskControls task={taskDetail({ state: "waiting", on: "approval", verbs: ["message", "go", "stop"], message: undefined, plan: PLAN })} />);
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    const dialog = screen.getByRole("dialog", { name: "Approve the plan on acme/api#7?" });
    const budget = within(dialog).getByLabelText("Budget for the task, in dollars (optional)");
    for (const bad of ["0", "501", "2.5"]) {
      fireEvent.change(budget, { target: { value: bad } });
      expect(within(dialog).getByText("Enter a whole number of dollars from 1 to 500.")).toBeInTheDocument();
      expect(within(dialog).getByRole("button", { name: "Approve" })).toBeDisabled();
    }
    fireEvent.change(budget, { target: { value: "500" } });
    fireEvent.click(within(dialog).getByLabelText("Gates between phases: wait for approval after each phase"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Approve" }));
    expect(await screen.findByText("Approved. Phase 1 starts.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.go", body: { task: "github:acme/api#7", budget: 500, gates: "phase" } }]);
    expect(approveBudget("")).toBeUndefined();
    expect(approveBudget("1")).toBe(1);
  });
});

describe("TaskControls: Resume", () => {
  const PAUSED = taskDetail({ state: "paused", verbs: ["resume", "stop"], message: undefined });
  const ON_BUDGET = taskDetail({ state: "waiting", on: "budget", verbs: ["resume", "stop"], message: undefined });

  function resume() {
    const { writes, record } = recorder();
    fakeApi({ "/api/ops/task.resume": (url, init) => (record(url, init), json(200, answered("accepted", "abox resumed the task."))) });
    return writes;
  }

  it("offers the budget on a paused task, optional, and sends it only when one is typed", async () => {
    const writes = resume();
    renderView(<TaskControls task={PAUSED} />);
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    const dialog = screen.getByRole("dialog", { name: "Resume the task on acme/api#7?" });
    expect(within(dialog).queryByText("The task reached its budget. Add to the budget to let it continue.")).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText("Add to the budget, in dollars (optional)")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume" }));
    expect(await screen.findByText("abox resumed the task.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.resume", body: { task: "github:acme/api#7" } }]);
  });

  it("adds a typed budget on a paused task, and refuses one out of range", async () => {
    const writes = resume();
    renderView(<TaskControls task={PAUSED} />);
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    const dialog = screen.getByRole("dialog", { name: "Resume the task on acme/api#7?" });
    const budget = within(dialog).getByLabelText("Add to the budget, in dollars (optional)");
    for (const bad of ["0", "101", "2.5"]) {
      fireEvent.change(budget, { target: { value: bad } });
      expect(within(dialog).getByText("Enter a whole number of dollars from 1 to 100.")).toBeInTheDocument();
      expect(within(dialog).getByRole("button", { name: "Resume" })).toBeDisabled();
    }
    fireEvent.change(budget, { target: { value: "5" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume" }));
    expect(await screen.findByText("abox resumed the task.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.resume", body: { task: "github:acme/api#7", budget: 5 } }]);
  });

  it("asks for the budget a task waiting on its budget needs, and sends it", async () => {
    const writes = resume();
    renderView(<TaskControls task={ON_BUDGET} />);
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    const dialog = screen.getByRole("dialog", { name: "Resume the task on acme/api#7?" });
    expect(within(dialog).getByText("The task reached its budget. Add to the budget to let it continue.")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("Add to the budget, in dollars"), { target: { value: "10" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume" }));
    expect(await screen.findByText("abox resumed the task.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.resume", body: { task: "github:acme/api#7", budget: 10 } }]);
  });
});
