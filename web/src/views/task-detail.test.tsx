import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpControlAnswer, OpTaskDetail } from "@api/types";

import { RunActions } from "@/components/controls/run-actions";
import { runDetail, runRow, taskDetail } from "@/test-data";
import { renderRoute, renderView } from "@/test-render";
import { fakeApi, json } from "@/test-server";

import { TaskDetailPage } from "./task-detail";

const KEY = "github:acme/api#7";
const ID = "a".repeat(16);
const shown = (task: OpTaskDetail) => () => json(200, { id: ID, ok: true, result: task });
const answered = (answer: OpControlAnswer["answer"], why: string, more: Partial<OpControlAnswer> = {}) =>
  json(200, { id: ID, ok: true, result: { answer, why, task: { key: KEY, source: "github", thread: "acme/api#7", repo: "acme/api", state: "working" }, ...more } });
const refused = (why: string) => json(403, { id: ID, error: why, kind: "refused" });

/** The writes' paths and bodies. */
function recorder() {
  const writes: Array<{ path: string; body: unknown }> = [];
  const record = (url: URL, init: RequestInit) => {
    writes.push({ path: url.pathname, body: typeof init.body === "string" ? JSON.parse(init.body) : undefined });
  };
  return { writes, record };
}

const page = (task: OpTaskDetail, routes: Parameters<typeof fakeApi>[0] = {}) => {
  fakeApi({ "/api/ops/task.show": shown(task), ...routes });
  return renderRoute("/tasks/:key", <TaskDetailPage />, `/tasks/${encodeURIComponent(task.key)}`);
};

describe("TaskDetailPage", () => {
  it("shows the task's state, phase, cost, queued steers, kept work and its runs, each a link to its run page", async () => {
    const runs = ["20261218090000000-00000001", "20261218100000000-00000002"];
    page(taskDetail({ state: "waiting", phase: "planning", on: "answers", cost_usd: 1.25, steers: 2, runs, kept: [{ repo: "acme/api", branch: "agent/7", base: "abc" }], verbs: ["message", "stop"], message: "answer" }));
    expect(await screen.findByRole("heading", { name: "acme/api#7" })).toBeInTheDocument();
    const summary = screen.getByLabelText("Summary", { selector: "dl" });
    expect(summary).toHaveTextContent("waiting");
    expect(summary).toHaveTextContent("It waits for answers on its thread.");
    expect(summary).toHaveTextContent("planning");
    expect(summary).toHaveTextContent("$1.25");
    expect(summary).toHaveTextContent("Queued steers2");
    expect(within(screen.getByRole("list", { name: "Kept work" })).getByText("agent/7")).toBeInTheDocument();
    for (const runId of runs) expect(screen.getByRole("link", { name: runId })).toHaveAttribute("href", `/runs/${runId}`);
  });

  it("says a confirmation wait's reason, as the CLI's waiting (on confirm)", async () => {
    page(taskDetail({ state: "waiting", on: "confirm", verbs: ["message", "stop"], message: "answer" }));
    expect(await screen.findByRole("heading", { name: "acme/api#7" })).toBeInTheDocument();
    expect(screen.getByLabelText("Summary", { selector: "dl" })).toHaveTextContent("A change to a decision waits for a yes or a no on its thread.");
  });

  it("says so when the box has no such task", async () => {
    fakeApi({ "/api/ops/task.show": () => refused("no such task") });
    renderRoute("/tasks/:key", <TaskDetailPage />, `/tasks/${encodeURIComponent("github:acme/api#9")}`);
    expect(await screen.findByText("There is no such task")).toBeInTheDocument();
  });
});

describe("TaskDetailPage: the controls its state allows", () => {
  const buttons = () => screen.queryAllByRole("button").map((button) => button.textContent);

  it("offers Stop and Steer on a working task, and no Retry", async () => {
    page(taskDetail());
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Steer" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });

  it("offers only Retry on a blocked task, nothing on one in review or done", async () => {
    const { unmount } = page(taskDetail({ state: "blocked", verbs: ["message"], message: "retry" }));
    expect(await screen.findByRole("button", { name: "Retry" })).toBeInTheDocument();
    expect(buttons()).toEqual(["Retry"]);
    expect(screen.queryByRole("textbox", { name: "Steer" })).not.toBeInTheDocument();
    unmount();
    const review = page(taskDetail({ state: "review", verbs: ["message"], message: "correct" }));
    // agentd refuses a steer there: a comment on the thread corrects the change
    expect(await screen.findByRole("heading", { name: "acme/api#7" })).toBeInTheDocument();
    expect(buttons()).toEqual([]);
    expect(screen.queryByRole("textbox", { name: "Steer" })).not.toBeInTheDocument();
    review.unmount();
    page(taskDetail({ state: "done", verbs: [], message: undefined }));
    expect(await screen.findByRole("heading", { name: "acme/api#7" })).toBeInTheDocument();
    expect(buttons()).toEqual([]);
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("stops the task once confirmed and shows the accepted answer with its why", async () => {
    const { writes, record } = recorder();
    page(taskDetail(), { "/api/ops/task.stop": (url, init) => (record(url, init), answered("accepted", "The run was stopped.")) });
    fireEvent.click(await screen.findByRole("button", { name: "Stop" }));
    const dialog = screen.getByRole("dialog", { name: "Stop the task on acme/api#7?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Stop the task" }));
    expect(await screen.findByText("The run was stopped.")).toBeInTheDocument();
    expect(screen.getByText("Accepted")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.stop", body: { task: KEY } }]);
  });

  it("says what a stop does in the task's state (a stop with no run cancels a waiting, paused, review or blocked task)", async () => {
    const cases: Array<[Partial<OpTaskDetail>, string]> = [
      [{}, "It interrupts the run and keeps the run's work on its branch."],
      [{ state: "queued" }, "It removes the start that waits in the queue."],
      [{ state: "waiting", on: "answers" }, "It stops waiting for answers and cancels the task."],
      [{ state: "waiting", on: "confirm" }, "It cancels the task and keeps its work."],
      [{ state: "paused" }, "It cancels the task and keeps its work."],
      [{ state: "blocked" }, "It cancels the task and keeps its work."],
    ];
    for (const [fields, words] of cases) {
      const { unmount } = page(taskDetail({ ...fields, verbs: ["stop"] }));
      fireEvent.click(await screen.findByRole("button", { name: "Stop" }));
      const dialog = screen.getByRole("dialog", { name: "Stop the task on acme/api#7?" });
      expect(dialog).toHaveTextContent(words);
      expect(dialog).toHaveTextContent("You can retry the task later.");
      unmount();
    }
  });

  it("shows a refused stop as an alert with its reason, in the confirmation", async () => {
    page(taskDetail(), { "/api/ops/task.stop": () => refused("nothing is running on acme/api#7 to stop") });
    fireEvent.click(await screen.findByRole("button", { name: "Stop" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the task" }));
    const alert = await within(screen.getByRole("dialog")).findByRole("alert");
    expect(alert).toHaveTextContent("Refused");
    expect(alert).toHaveTextContent("Nothing is running on acme/api#7 to stop.");
  });

  it("retries with the optional message and shows a queued answer", async () => {
    const { writes, record } = recorder();
    page(taskDetail({ state: "blocked", verbs: ["message"], message: "retry" }), { "/api/ops/task.retry": (url, init) => (record(url, init), answered("queued", "agentd is busy. It acts on this at its next tick, unless it restarts first.")) });
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    const dialog = screen.getByRole("dialog", { name: "Retry the task on acme/api#7?" });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "Message (optional)" }), { target: { value: "  use the v2 API  " } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("agentd is busy. It acts on this at its next tick, unless it restarts first.")).toBeInTheDocument();
    expect(screen.getByText("Queued")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.retry", body: { task: KEY, message: "use the v2 API" } }]);
  });

  it("retries a stopped task without a message, and shows a refusal as an alert", async () => {
    const { writes, record } = recorder();
    page(taskDetail({ state: "cancelled", verbs: ["message"], message: "start" }), { "/api/ops/task.retry": (url, init) => (record(url, init), refused("a run is working on this thread now")) });
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Retry" }));
    expect(await within(screen.getByRole("dialog")).findByText("A run is working on this thread now.")).toBeInTheDocument();
    expect(within(screen.getByRole("dialog")).getByText("Refused")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.retry", body: { task: KEY } }]);
  });

  it("sends a steer and shows when it applies: now, or after this step", async () => {
    const { writes, record } = recorder();
    let applied: "now" | "after-step" = "now";
    page(taskDetail(), { "/api/ops/task.steer": (url, init) => (record(url, init), answered("accepted", "The run reads it.", { applied })) });
    const box = await screen.findByRole("textbox", { name: "Steer" });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.change(box, { target: { value: "add a test" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Accepted (applied now)")).toBeInTheDocument();
    expect(box).toHaveValue("");
    applied = "after-step";
    fireEvent.change(box, { target: { value: "and a doc" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Accepted (for after this step)")).toBeInTheDocument();
    expect(writes).toEqual([
      { path: "/api/ops/task.steer", body: { task: KEY, text: "add a test" } },
      { path: "/api/ops/task.steer", body: { task: KEY, text: "and a doc" } },
    ]);
  });

  it("shows a queued steer, and a refused one as an alert with its reason", async () => {
    let refuse = false;
    page(taskDetail({ state: "queued", verbs: ["message", "stop"], message: "steer" }), {
      "/api/ops/task.steer": () => (refuse ? refused("the task is not running") : answered("queued", "It waits for the run to start.")),
    });
    const box = await screen.findByRole("textbox", { name: "Steer" });
    fireEvent.change(box, { target: { value: "first" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("It waits for the run to start.")).toBeInTheDocument();
    expect(screen.getByText("Queued")).toBeInTheDocument();
    refuse = true;
    fireEvent.change(box, { target: { value: "second" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Refused");
    expect(alert).toHaveTextContent("The task is not running.");
  });
});

describe("RunActions: the run's task", () => {
  it("links to the run's task page, beside its actions or without any", () => {
    fakeApi({});
    const { unmount } = renderView(<RunActions run={runRow({ run_id: "run-1", source: "github", thread: "acme/api#7", outcome: "running" })} />);
    expect(screen.getByRole("link", { name: "Show the task" })).toHaveAttribute("href", `/tasks/${encodeURIComponent(KEY)}`);
    expect(screen.getByRole("button", { name: "Stop this run" })).toBeInTheDocument();
    unmount();
    renderView(<RunActions run={runRow({ run_id: "run-1", source: "github", thread: "acme/api#7", outcome: "delivered" })} />);
    expect(screen.getByRole("link", { name: "Show the task" })).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows a refused stop as an alert with its reason", async () => {
    fakeApi({ "/api/ops/task.stop": () => refused("run-1 is not in flight") });
    renderView(<RunActions run={runRow({ run_id: "run-1", source: "github", thread: "acme/api#7", outcome: "running" })} />);
    fireEvent.click(screen.getByRole("button", { name: "Stop this run" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop the run" }));
    const alert = await within(screen.getByRole("dialog")).findByRole("alert");
    expect(alert).toHaveTextContent("Refused");
    expect(alert).toHaveTextContent("Run-1 is not in flight.");
  });
});

describe("TaskDetailPage: pause, resume and the handoffs", () => {
  const handoffs = (body: unknown) =>
    body !== null && typeof body === "object" && "n" in body
      ? json(200, {
          id: ID,
          ok: true,
          result: {
            handoff: {
              n: 2,
              session: 2,
              at: "2026-12-18T10:30:00.000Z",
              run: "20261218100000000-00000002",
              reason: "pause",
              fields: { goal: "Ship <script>alert(1)</script> the API\nwith tests", done: ["wrote **the** client"], next: ["add the docs"], pitfalls: ["<b>flaky</b> test"] },
            },
          },
        })
      : json(200, {
          id: ID,
          ok: true,
          result: {
            handoffs: [
              { n: 1, at: "2026-12-18T09:00:00.000Z", reason: "point", run: "20261218090000000-00000001", goal: "Build the client" },
              { n: 2, at: "2026-12-18T10:30:00.000Z", reason: "pause", run: "20261218100000000-00000002", goal: "Ship <script>alert(1)</script> the API" },
            ],
          },
        });

  it("offers Pause beside Stop on a working task, and Resume without Pause on a paused one", async () => {
    const { unmount } = page(taskDetail());
    expect(await screen.findByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
    unmount();
    page(taskDetail({ state: "paused", verbs: ["resume", "stop", "status"], message: undefined, paused: { by: "alice", at: "2026-12-18T10:00:00.000Z", reason: "person" } }));
    expect(await screen.findByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Steer" })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Long run")).toHaveTextContent("Paused by alice.");
  });

  it("shows the session, the budget and the session limit's pause in the header", async () => {
    page(taskDetail({ state: "paused", verbs: ["resume", "stop", "status"], session: { n: 3, tokens: 182_400, point: 300_000 }, budget: { limit_usd: 12, spent_usd: 2.04 }, paused: { by: "agentd", at: "2026-12-18T10:00:00.000Z", reason: "limit" } }));
    const line = await screen.findByLabelText("Long run");
    expect(line).toHaveTextContent("Agent's session 3 · 182k of 300k");
    expect(line).toHaveTextContent("Budget $2.04 of $12.00");
    expect(line).toHaveTextContent("Paused at the limit of agent sessions.");
  });

  it("pauses the task once confirmed and shows the answer", async () => {
    const { writes, record } = recorder();
    page(taskDetail(), { "/api/ops/task.pause": (url, init) => (record(url, init), answered("accepted", "The task pauses after it hands off.")) });
    fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Pause the task on acme/api#7?" })).getByRole("button", { name: "Pause the task" }));
    expect(await screen.findByText("The task pauses after it hands off.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.pause", body: { task: KEY } }]);
  });

  it("resumes a paused task with a new direction and an optional budget left empty, and shows a refusal as an alert", async () => {
    const { writes, record } = recorder();
    let refuse = false;
    page(taskDetail({ state: "paused", verbs: ["resume", "stop", "status"], message: undefined }), {
      "/api/ops/task.resume": (url, init) => (record(url, init), refuse ? refused("the task is not paused") : answered("queued", "agentd is busy. It acts on this at its next tick, unless it restarts first.")),
    });
    fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
    let dialog = screen.getByRole("dialog", { name: "Resume the task on acme/api#7?" });
    expect(within(dialog).getByRole("textbox", { name: "Add to the budget, in dollars (optional)" })).toHaveValue("");
    fireEvent.change(within(dialog).getByRole("textbox", { name: "New direction (optional)" }), { target: { value: "  use the v2 API  " } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume" }));
    expect(await screen.findByText("agentd is busy. It acts on this at its next tick, unless it restarts first.")).toBeInTheDocument();
    refuse = true;
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Resume" }));
    const alert = await within(dialog).findByRole("alert");
    expect(alert).toHaveTextContent("Refused");
    expect(alert).toHaveTextContent("The task is not paused.");
    expect(writes).toEqual([
      { path: "/api/ops/task.resume", body: { task: KEY, text: "use the v2 API" } },
      { path: "/api/ops/task.resume", body: { task: KEY } },
    ]);
  });

  it("resumes a task that waits on its budget with the dollars to add, a whole number from 1 to 100", async () => {
    const { writes, record } = recorder();
    page(taskDetail({ state: "waiting", on: "budget", verbs: ["resume", "stop", "status"], message: undefined }), {
      "/api/ops/task.resume": (url, init) => (record(url, init), answered("accepted", "The task resumes.")),
    });
    expect((await screen.findAllByText("waiting for budget"))[0]).toHaveAttribute("class", expect.stringContaining("truncate"));
    expect(screen.getByLabelText("Summary", { selector: "dl" })).toHaveTextContent("It reached its budget. Resume it to add to the budget.");
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    const dialog = screen.getByRole("dialog");
    const budget = within(dialog).getByRole("textbox", { name: "Add to the budget, in dollars" });
    const confirm = within(dialog).getByRole("button", { name: "Resume" });
    for (const bad of ["0", "101", "2.5", "five"]) {
      fireEvent.change(budget, { target: { value: bad } });
      expect(confirm).toBeDisabled();
      expect(within(dialog).getByText("Enter a whole number of dollars from 1 to 100.")).toBeInTheDocument();
    }
    fireEvent.change(budget, { target: { value: "5" } });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);
    expect(await screen.findByText("The task resumes.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.resume", body: { task: KEY, budget: 5 } }]);
  });

  it("lists the handoffs and shows one field by field, the agent's words as text", async () => {
    const asked: unknown[] = [];
    page(taskDetail({ handoffs: 2 }), {
      "/api/ops/task.handoff": (_url, init) => {
        const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
        asked.push(body);
        return handoffs(body);
      },
    });
    const list = await screen.findByRole("list", { name: "Handoffs" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("Handoff 1");
    expect(items[0]).toHaveTextContent("handoff point");
    expect(items[0]).toHaveTextContent("Build the client");
    expect(items[1]).toHaveTextContent("paused");
    expect(items[1]).toHaveTextContent("Ship <script>alert(1)</script> the API");
    fireEvent.click(within(list).getByRole("button", { name: "Handoff 2" }));
    const one = await screen.findByRole("region", { name: "Handoff 2" });
    expect(within(one).getByText(/Ship <script>alert\(1\)<\/script> the API/)).toBeInTheDocument();
    expect(one.querySelector("script")).toBeNull();
    expect(one.querySelector("b")).toBeNull();
    expect(one.querySelector("strong")).toBeNull();
    expect(within(within(one).getByRole("list", { name: "Done" })).getByText("wrote **the** client")).toBeInTheDocument();
    expect(within(within(one).getByRole("list", { name: "Next" })).getByText("add the docs")).toBeInTheDocument();
    expect(within(within(one).getByRole("list", { name: "Pitfalls" })).getByText("<b>flaky</b> test")).toBeInTheDocument();
    expect(within(one).queryByRole("list", { name: "Decisions" })).not.toBeInTheDocument();
    expect(within(one).getByRole("link", { name: "20261218100000000-00000002" })).toHaveAttribute("href", "/runs/20261218100000000-00000002");
    expect(asked.map((body) => (body as { n?: number }).n)).toEqual([undefined, 2]);
  });

  it("says so when the task has no handoff, and asks the box for none", async () => {
    const asked = fakeApi({ "/api/ops/task.show": shown(taskDetail()) });
    renderRoute("/tasks/:key", <TaskDetailPage />, `/tasks/${encodeURIComponent(KEY)}`);
    expect(await screen.findByText("This task has no handoff yet.")).toBeInTheDocument();
    expect(asked).not.toContain("/api/ops/task.handoff");
  });
});

describe("TaskDetailPage: the decisions, the explorer and the chatter", () => {
  const entry = (n: number, more: Record<string, unknown> = {}) => ({ n, round: 1, by: "triage", topic: `Topic ${n}`, question: "q", recommended: "r", ...more });
  const log = {
    decisions: [
      entry(1, { answer: "Postgres <script>alert(1)</script>", how: "yes", person: "alice" }),
      ...Array.from({ length: 19 }, (_, i) => entry(i + 2, { answer: `**answer** ${i + 2}`, how: "reply", person: "bob" })),
      entry(21, { round: 2, by: "lead" }),
      entry(22, { round: 2, by: "lead" }),
    ],
    round: { n: 2, open: [21, 22], by: "lead" },
    confirm: [{ n: 20, now: "SQLite" }],
  };

  it("lists the newest 20 decisions as text, the open ones marked, a change asked and the open round", async () => {
    page(taskDetail({ decisions: 22, round: { n: 2, open: [21, 22] } }), { "/api/ops/task.decisions": () => json(200, { id: ID, ok: true, result: log }) });
    const list = await screen.findByRole("list", { name: "Decisions" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(20);
    expect(items[0]).toHaveTextContent("3. Topic 3: **answer** 3 (reply, bob)");
    expect(items[17]).toHaveTextContent("20. Topic 20: **answer** 20 (reply, bob) · change asked: SQLite (waiting for yes or no)");
    expect(items[18]).toHaveTextContent("21. Topic 21: open");
    expect(screen.getByText("2 earlier not shown.")).toBeInTheDocument();
    expect(screen.getByText("Round 2: waiting for answers to 21 and 22.")).toBeInTheDocument();
    expect(list.querySelector("script, b, strong")).toBeNull();
  });

  it("has no Decisions section and asks for none when the task has no log; shows the explorer, a followed done task and the chatter", async () => {
    const asked = fakeApi({
      "/api/ops/task.show": shown(
        taskDetail({
          state: "done",
          followed: true,
          explore: { state: "running", at: "2026-12-18T10:00:00.000Z" },
          chatter: [
            { by: "bob", at: "2026-12-18T09:00:00.000Z" },
            { by: "<b>carol</b>", at: "2026-12-18T09:30:00.000Z" },
          ],
        }),
      ),
    });
    renderRoute("/tasks/:key", <TaskDetailPage />, `/tasks/${encodeURIComponent(KEY)}`);
    expect(await screen.findByText("done · followed until closed · answering")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Decisions" })).not.toBeInTheDocument();
    expect(asked).not.toContain("/api/ops/task.decisions");
    const chatter = screen.getByRole("list", { name: "Talk between people" });
    const items = within(chatter).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("<b>carol</b>");
    expect(items[1]).toHaveTextContent("bob");
    expect(chatter.querySelector("b")).toBeNull();
  });

  it("shows a queued question, and one the day's budget holds", async () => {
    page(taskDetail({ explore: { state: "queued", at: "2026-12-18T10:00:00.000Z", capped: true } }));
    expect(await screen.findByText("question waiting for the day's budget")).toBeInTheDocument();
    expect(screen.queryByText("Read, no action: talk between people")).not.toBeInTheDocument();
  });
});

describe("TaskDetailPage: the plan", () => {
  it("shows the plan's stage, folder, gates, approval and each phase's items, and Approve at a gate", async () => {
    page(
      taskDetail({
        state: "waiting",
        on: "approval",
        phase: undefined,
        verbs: ["message", "go", "stop"],
        message: undefined,
        plan: {
          stage: "approval",
          dir: "plans/7-v2",
          url: "https://example.test/acme/api/pull/8",
          phase: 2,
          gates: "phase",
          phases: [
            { title: "Schema <b>bold</b>", done: 2, total: 2 },
            { title: "API", done: 0, total: 3 },
          ],
          approved: { by: "alice", at: "2026-12-18T10:00:00.000Z", budget: 12 },
        },
      }),
    );
    const plan = await screen.findByRole("region", { name: "Plan" });
    expect(within(plan).getByText("Waiting for approval")).toBeInTheDocument();
    expect(within(plan).getByText("plans/7-v2")).toBeInTheDocument();
    expect(within(plan).getByText("After each phase")).toBeInTheDocument();
    expect(within(plan).getByRole("link", { name: "the draft" })).toHaveAttribute("href", "https://example.test/acme/api/pull/8");
    expect(within(plan).getByText(/by alice, budget \$12\.00/)).toBeInTheDocument();
    const phases = screen.getByRole("list", { name: "Phases" });
    expect(within(phases).getByText("1. Schema <b>bold</b>")).toBeInTheDocument();
    expect(within(phases).getByText("0 of 3 items · next or running")).toBeInTheDocument();
    expect(screen.getByText("Its plan waits for a person's approval.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(screen.getByRole("dialog", { name: "Start the next phase on acme/api#7?" })).toBeInTheDocument();
  });

  it("links the draft only when it is an https page", async () => {
    page(taskDetail({ plan: { stage: "approval", dir: "plans/7-v2", url: "javascript:alert(1)", phases: [] } }));
    const plan = await screen.findByRole("region", { name: "Plan" });
    expect(within(plan).getByText("plans/7-v2")).toBeInTheDocument();
    expect(within(plan).queryByRole("link")).not.toBeInTheDocument();
  });

  it("has no Plan section on a task without a plan", async () => {
    page(taskDetail());
    await screen.findByRole("heading", { name: "acme/api#7" });
    expect(screen.queryByRole("region", { name: "Plan" })).not.toBeInTheDocument();
  });
});

describe("TaskDetailPage: a change that waits for approval to push", () => {
  const RUN = "20261227100000000-00000001";
  const held = (over: Partial<OpTaskDetail> = {}) =>
    taskDetail({
      state: "waiting",
      on: "push",
      phase: undefined,
      runs: [RUN],
      verbs: ["message", "go", "stop"],
      message: "change",
      push: {
        id: "0123456789",
        at: "2026-12-27T10:00:00.000Z",
        files: [
          { repo: "acme/api", paths: ["ci/<b>build</b>.yml", "OWNERS"], more: 3 },
          { repo: "acme/web", paths: ["ci/web.yml"] },
        ],
        note: "The box's credential cannot push these files.",
      },
      ...over,
    });

  it("shows the files per repository, the note, the warning and the change to read, and approves the change it showed", async () => {
    const { writes, record } = recorder();
    page(held(), {
      [`/api/runs/${RUN}`]: () => json(200, runDetail({}, { run_id: RUN, outcome: "paused", reason: "push" })),
      "/api/ops/task.go": (url, init) => (record(url, init), answered("accepted", "Approved. abox pushes the change.")),
    });
    const panel = await screen.findByRole("alert");
    expect(panel).toHaveTextContent("Its change touches security-sensitive files. Approve it before abox pushes it.");
    expect(screen.getAllByText("waiting for approval").length).toBeGreaterThan(0);
    const api = within(panel).getByRole("list", { name: "Security-sensitive files in acme/api" });
    expect(api).toHaveTextContent("ci/<b>build</b>.yml");
    expect(api).toHaveTextContent("and 3 more");
    expect(within(panel).getByRole("list", { name: "Security-sensitive files in acme/web" })).toHaveTextContent("ci/web.yml");
    expect(panel).toHaveTextContent("The box's credential cannot push these files.");
    expect(panel).toHaveTextContent("A changed CI file can run as soon as abox pushes it, with the repository's secrets.");
    expect(await within(panel).findByRole("link", { name: "Read the change before you approve it" })).toHaveAttribute("href", `/runs/${RUN}`);
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept the recommended answers" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
    fireEvent.click(within(panel).getByRole("button", { name: "Approve and push" }));
    const dialog = screen.getByRole("dialog", { name: "Approve the change on acme/api#7?" });
    expect(dialog).toHaveTextContent("ci/web.yml");
    expect(writes).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Approve and push" }));
    expect(await screen.findByText("Approved. abox pushes the change.")).toBeInTheDocument();
    expect(writes).toEqual([{ path: "/api/ops/task.go", body: { task: KEY, change: "0123456789" } }]);
  });

  it("has no link when the run's change was not stored", async () => {
    page(held(), { [`/api/runs/${RUN}`]: () => json(200, runDetail({}, { run_id: RUN, outcome: "paused", reason: "push", diff: null })) });
    const panel = await screen.findByRole("alert");
    expect(within(panel).queryByRole("link")).not.toBeInTheDocument();
  });

  it("links to the held run's change when an approved push failed", async () => {
    const failed = "20261227110000000-00000002";
    page(held({ runs: [RUN, failed] }), {
      [`/api/runs/${failed}`]: () => json(200, runDetail({ approves: RUN }, { run_id: failed, outcome: "blocked", block_class: "push", diff: null })),
      [`/api/runs/${RUN}`]: () => json(200, runDetail({}, { run_id: RUN, outcome: "paused", reason: "push" })),
    });
    expect(await screen.findByRole("link", { name: "Read the change before you approve it" })).toHaveAttribute("href", `/runs/${RUN}`);
  });
});
