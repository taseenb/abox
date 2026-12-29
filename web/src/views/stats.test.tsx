import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { StatsRow, StatsView } from "@api/types";

import { fakeApi, json } from "@/test-server";
import { askedFor, renderView } from "@/test-render";

import { StatsPage } from "./stats";

const tokens = (input: number, output: number) => ({ input, output, reasoning: 0, cache_read: 0, cache_write: 0 });
const row = (key: string, patch: Partial<StatsRow> = {}): StatsRow => ({ key, runs: 2, sessions: 3, cost_usd: 0.5, tokens: tokens(10_000, 2_000), unpriced: 0, median_session_s: 40, ...patch });

const stats = (patch: Partial<StatsView> = {}): StatsView => ({
  by: "model",
  from: "2026-10-28",
  to: "2026-11-10",
  repo: null,
  rows: [row("deepseek/flash", { cost_usd: 0.4 }), row("zai/glm-4.6", { cost_usd: 1.2, sessions: 5, unpriced: 2 }), row("(unknown)", { cost_usd: 0.1, median_session_s: null })],
  unitemised: { runs: 0, cost_usd: 0 },
  steps: [
    { step: "export", count: 4, failed: 0, median_ms: 1200, p90_ms: 2000 },
    { step: "tests", count: 4, failed: 1, median_ms: 45_000, p90_ms: 90_000 },
  ],
  ...patch,
});

const open = (url = "/stats") => renderView(<StatsPage />, url);
const bars = (name: string) => within(screen.getByRole("list", { name }));

describe("StatsPage", () => {
  it("ranks the models by cost, with a table of every measure and the steps' times", async () => {
    fakeApi({ "/api/stats": () => json(200, stats()) });
    open();
    const list = await screen.findByRole("list", { name: "Cost per model" });
    expect(within(list).getAllByRole("listitem").map((item) => item.getAttribute("data-key"))).toEqual(["zai/glm-4.6", "deepseek/flash", "(unknown)"]);
    expect(bars("Cost per model").getByText("$1.20")).toBeInTheDocument();
    const table = within(screen.getByRole("table", { name: "Sessions per model" }));
    expect(table.getByText("2 unpriced")).toBeInTheDocument();
    expect(table.getAllByText("10K in · 2K out")).toHaveLength(3);
    expect(table.getAllByText("40 s")).toHaveLength(2);
    const steps = within(screen.getByRole("table", { name: "Delivery steps" }));
    expect(steps.getByText("export")).toBeInTheDocument();
    expect(steps.getByText("45 s")).toBeInTheDocument();
    expect(steps.getByText("1 m 30 s")).toBeInTheDocument();
    expect(screen.getByText(/to .* \(UTC days\), every repository\./)).toBeInTheDocument();
    expect(screen.queryByText(/The explorer and the interpreter have no run/)).toBeNull();
  });

  it("draws the neutral series for models, and an unknown key quietly", async () => {
    fakeApi({ "/api/stats": () => json(200, stats()) });
    open();
    const list = await screen.findByRole("list", { name: "Cost per model" });
    const fill = (key: string) => (list.querySelector(`[data-key="${key}"] [data-bar]`) as HTMLElement).style.backgroundColor;
    expect(fill("zai/glm-4.6")).toBe("var(--chart-2)");
    expect(fill("(unknown)")).toBe("var(--look-line)");
  });

  it("colours a role's bar in its role's colour", async () => {
    fakeApi({ "/api/stats": () => json(200, stats({ by: "role", rows: [row("lead"), row("builder", { cost_usd: 2 }), row("docs-writer")] })) });
    open("/stats?by=role");
    const list = await screen.findByRole("list", { name: "Cost per role" });
    const fill = (key: string) => (list.querySelector(`[data-key="${key}"] [data-bar]`) as HTMLElement).style.backgroundColor;
    expect(fill("builder")).toBe("var(--agent-builder)");
    expect(fill("lead")).toBe("var(--agent-lead)");
    expect(fill("docs-writer")).toBe("var(--agent-spare1)");
  });

  it("shows the explorer and the interpreter by their cost alone: no run, session or token figure", async () => {
    const side = (key: string, cost_usd: number) => row(key, { runs: 0, sessions: 0, cost_usd, tokens: tokens(0, 0), median_session_s: null });
    fakeApi({ "/api/stats": () => json(200, stats({ by: "role", rows: [row("builder", { cost_usd: 2 }), side("explorer", 0.3), side("interpreter", 0.05)] })) });
    open("/stats?by=role");
    const list = await screen.findByRole("list", { name: "Cost per role" });
    expect(within(list).getAllByRole("listitem").map((item) => item.getAttribute("data-key"))).toEqual(["builder", "explorer", "interpreter"]);
    expect(within(list).getAllByRole("listitem")[0]).toHaveTextContent("3 sessions");
    expect(within(list).getAllByRole("listitem")[1]).not.toHaveTextContent("session"); // no "0 sessions"
    const table = within(screen.getByRole("table", { name: "Sessions per role" }));
    const cellsOf = (key: string) => within(table.getByText(key).closest("tr") as HTMLElement).getAllByRole("cell").map((cell) => cell.textContent);
    expect(cellsOf("explorer")).toEqual(["explorer", "—", "—", "$0.30", "—", "—"]);
    expect(cellsOf("builder")).toEqual(["builder", "2", "3", "$2.00", "10K in · 2K out", "40 s"]);
    expect(screen.getByText(/The explorer and the interpreter have no run or session: only their cost counts\./)).toBeInTheDocument();
  });

  it("asks the server for the grouping, the days and the repository in the URL, and keeps them there", async () => {
    const asked = fakeApi({ "/api/stats": (url) => json(200, stats({ by: (url.searchParams.get("by") ?? "model") as StatsView["by"], repo: url.searchParams.get("repo") })) });
    open("/stats?by=provider&from=2026-11-01&to=2026-11-05&repo=acme%2Fapi");
    await screen.findByRole("list", { name: "Cost per provider" });
    const last = askedFor(asked.urls, "/api/stats").at(-1) as URL;
    expect(Object.fromEntries(last.searchParams)).toEqual({ by: "provider", from: "2026-11-01", to: "2026-11-05", repo: "acme/api" });
    expect(screen.getByText(/, acme\/api only\./)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Group by"), { target: { value: "role" } });
    expect(window.location.search).toBe("?by=role&from=2026-11-01&to=2026-11-05&repo=acme%2Fapi");
    await screen.findByRole("list", { name: "Cost per role" });
    fireEvent.click(screen.getByRole("button", { name: "Last 14 days, every repository" }));
    expect(window.location.search).toBe("?by=role");
  });

  it("applies a repository when the form is submitted", async () => {
    fakeApi({ "/api/stats": () => json(200, stats()) });
    open();
    await screen.findByRole("list", { name: "Cost per model" });
    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: " acme/web " } });
    expect(window.location.search).toBe("");
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(window.location.search).toBe("?repo=acme%2Fweb");
  });

  it("switches what the bars show; a key with no span says so", async () => {
    fakeApi({ "/api/stats": () => json(200, stats()) });
    open("/stats?measure=median");
    const list = await screen.findByRole("list", { name: "Median session per model" });
    expect(within(list).getByText("no span recorded")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Bars show"), { target: { value: "sessions" } });
    const sessions = await screen.findByRole("list", { name: "Sessions per model" });
    expect(within(sessions).getAllByRole("listitem")[0]).toHaveAttribute("data-key", "zai/glm-4.6");
  });

  it("says what cost no session accounts for", async () => {
    fakeApi({ "/api/stats": () => json(200, stats({ unitemised: { runs: 2, cost_usd: 0.75 } })) });
    open();
    expect(await screen.findByText("Cost not assigned to a session")).toBeInTheDocument();
    expect(screen.getByText(/\$0\.75 of this period's cost is not in any row above\. It comes from 2 runs that list no session/)).toBeInTheDocument();
  });

  it("says when the period has no session and no step", async () => {
    fakeApi({ "/api/stats": () => json(200, stats({ rows: [], steps: [] })) });
    open();
    expect(await screen.findByText("No agent session in this period")).toBeInTheDocument();
    // EmptyState, as the sessions' beside it
    expect(screen.getByText("No delivery step was recorded in this period").closest(".border-dashed")).not.toBeNull();
  });

  it("says when the statistics could not be read", async () => {
    fakeApi({ "/api/stats": () => json(400, { error: "from is after to" }) });
    open("/stats?from=2026-11-10&to=2026-11-01");
    expect(await screen.findByText("Could not read the statistics")).toBeInTheDocument();
    expect(screen.getByText(/from is after to/)).toBeInTheDocument();
  });
});
