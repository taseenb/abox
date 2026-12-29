import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { OpTaskDetail } from "@api/types";

import { taskDetail as task } from "@/test-data";
import { renderView } from "@/test-render";
import { fakeApi, json } from "@/test-server";

import { TasksPage } from "./tasks";

const listed = (tasks: OpTaskDetail[]) => json(200, { id: "a".repeat(16), ok: true, result: { tasks } });

describe("TasksPage", () => {
  it("lists the open tasks: each thread links to its task page, with its repository or project, state, phase and cost", async () => {
    fakeApi({
      "/api/ops/task.list": () =>
        listed([task(), task({ key: "github:acme/web#3", thread: "acme/web#3", repo: "acme/web", project: "shop", state: "blocked", phase: undefined, cost_usd: 1.5, verbs: ["message"], message: "retry" })]),
    });
    renderView(<TasksPage />);
    const link = await screen.findByRole("link", { name: "acme/api#7" });
    expect(link).toHaveAttribute("href", `/tasks/${encodeURIComponent("github:acme/api#7")}`);
    const table = screen.getByRole("table", { name: "Tasks" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("acme/api");
    expect(rows[1]).toHaveTextContent("working");
    expect(rows[1]).toHaveTextContent("building");
    expect(rows[1]).toHaveTextContent("$0.42");
    expect(rows[2]).toHaveTextContent("shop");
    expect(rows[2]).toHaveTextContent("blocked");
    expect(rows[2]).toHaveTextContent("$1.50");
  });

  it("shows a paused task and one waiting on its budget with the paused tone", async () => {
    fakeApi({
      "/api/ops/task.list": () =>
        listed([
          task({ state: "paused", verbs: ["resume", "stop", "status"], message: undefined }),
          task({ key: "github:acme/web#3", thread: "acme/web#3", state: "waiting", on: "budget", verbs: ["resume", "stop", "status"], message: undefined }),
          task({ key: "github:acme/web#4", thread: "acme/web#4", state: "waiting", on: "answers", verbs: ["message", "stop"], message: "answer" }),
          // a change held before its push
          task({ key: "github:acme/web#5", thread: "acme/web#5", state: "waiting", on: "push", verbs: ["message", "go", "stop"], message: "change" }),
        ]),
    });
    renderView(<TasksPage />);
    await screen.findByRole("link", { name: "acme/api#7" });
    const rows = within(screen.getByRole("table", { name: "Tasks" })).getAllByRole("row");
    const tone = (row: HTMLElement | undefined) => row?.querySelector("[data-tone]");
    expect(tone(rows[1])).toHaveTextContent("paused");
    expect(tone(rows[1])).toHaveAttribute("data-tone", "paused");
    expect(tone(rows[2])).toHaveTextContent("waiting for budget");
    expect(tone(rows[2])).toHaveAttribute("data-tone", "paused");
    expect(tone(rows[3])).toHaveTextContent("waiting");
    expect(tone(rows[3])).toHaveAttribute("data-tone", "warn");
    expect(tone(rows[4])).toHaveTextContent("waiting for approval");
    expect(tone(rows[4])).toHaveAttribute("data-tone", "warn");
  });

  it("says so when no task is open", async () => {
    fakeApi({ "/api/ops/task.list": () => listed([]) });
    renderView(<TasksPage />);
    expect(await screen.findByText("No task is open.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says so when the tasks cannot be read", async () => {
    fakeApi({ "/api/ops/task.list": () => json(500, { id: "a".repeat(16), error: "agentd is not running. Run `sudo abox doctor`.", kind: "failed" }) });
    renderView(<TasksPage />);
    expect(await screen.findByText("Could not read the tasks")).toBeInTheDocument();
  });
});
