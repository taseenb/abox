import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { OpPrompts } from "@api/types";
import PROMPTS_JSON from "@golden/ops/prompts-list.json";

import { fakeApi, IDLE, json, META } from "@/test-server";
import { liveRun, overview } from "@/test-data";
import { askedFor, renderView } from "@/test-render";

import { OverviewPage, windowOf } from "./overview";

afterEach(() => vi.useRealTimers());

const answer = (patch = {}) => ({ "/api/overview": () => json(200, overview(patch)) });
const tableOf = (name: string) => within(screen.getByRole("table", { name, hidden: true }));
const cells = (name: string) => tableOf(name).getAllByRole("row", { hidden: true }).slice(1).map((row) => within(row).getAllByRole("cell", { hidden: true }).map((cell) => cell.textContent));

describe("windowOf", () => {
  it("is the number of days the server accepts, else a fortnight", () => {
    expect(windowOf("30")).toBe(30);
    expect(windowOf("1")).toBe(1);
    expect(windowOf("90")).toBe(90);
    for (const bad of ["0", "91", "abc", "-3", "1.5", "", "007x", "100"]) expect(windowOf(bad)).toBe(14);
  });
});

describe("OverviewPage", () => {
  it("shows the totals of the window with their context", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    const card = (label: string) => screen.getByRole("heading", { name: label, level: 3 }).closest("article") as HTMLElement; // a stat card is an article
    expect(card("Runs")).toHaveTextContent("7");
    expect(card("Runs")).toHaveTextContent("4 delivered · 2 blocked");
    expect(card("Delivered")).toHaveTextContent("57% of runs");
    expect(card("Blocked")).toHaveTextContent("29% of runs · 1 retried");
    expect(card("Cost")).toHaveTextContent("$3.50");
    expect(card("Cost")).toHaveTextContent("$0.50 per run");
    expect(card("Tokens")).toHaveTextContent("125K");
    expect(card("Tokens")).toHaveTextContent("101K in · 24K out");
    expect(card("Duration (median)")).toHaveTextContent("2 m 00 s");
    expect(card("Duration (median)")).toHaveTextContent("p90: 15 m 00 s");
    expect(card("Retried")).toHaveTextContent("1");
    expect(within(card("Runs")).getByRole("img", { name: "Runs per day (trend)" })).toBeInTheDocument(); // the sparkline
  });

  it("shows today's spend against its budget, and says when there is no cap", async () => {
    fakeApi(answer());
    const first = renderView(<OverviewPage />, "/");
    const bar = await screen.findByRole("progressbar", { name: "Today's spend against the daily budget" });
    expect(bar).toHaveAttribute("aria-valuenow", "46");
    expect(screen.getByText("46% of $5.00 a day")).toBeInTheDocument();
    first.unmount();
    fakeApi(answer({ today: { day: "2026-11-10", spend_usd: 2.3, budget_usd: null } }));
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText(/No daily budget is set/)).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });

  it("clamps a spend over the budget to a full bar, and says how far over it is", async () => {
    fakeApi(answer({ today: { day: "2026-11-10", spend_usd: 9, budget_usd: 5 } }));
    renderView(<OverviewPage />, "/");
    expect(await screen.findByRole("progressbar")).toHaveAttribute("aria-valuenow", "100");
    expect(screen.getByText("180% of $5.00 a day")).toBeInTheDocument();
  });

  it("does not call 99.5% of the budget full: it rounds down, so a full bar means the budget is reached", async () => {
    fakeApi(answer({ today: { day: "2026-11-10", spend_usd: 4.975, budget_usd: 5 } }));
    renderView(<OverviewPage />, "/");
    expect(await screen.findByRole("progressbar")).toHaveAttribute("aria-valuenow", "99");
    expect(screen.getByText("99% of $5.00 a day")).toBeInTheDocument();
  });

  it("has a level 2 heading before the level 3 headings of the stat cards (no skipped level), and titles the tab", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    const levels = screen.getAllByRole("heading").map((heading) => Number(heading.tagName.slice(1)));
    expect(levels[0]).toBe(1);
    expect(levels[1]).toBe(2);
    expect(levels.slice(1).every((level, i, all) => i === 0 || level <= (all[i - 1] as number) + 1)).toBe(true);
    expect(document.title).toBe("Overview · abox");
  });

  it("draws runs per day as delivered, blocked and the rest, so the bars add up to the runs", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Per day" });
    expect(cells("Runs per day, delivered, blocked and other")).toEqual([
      ["2", "1", "0"],
      ["0", "0", "0"],
      ["2", "1", "1"],
    ]);
  });

  it("draws cost and tokens per day from the same series", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Per day" });
    expect(cells("Cost per day, runs and the explorer and interpreter")).toEqual([
      ["$1.20", "$0.00"],
      ["$0.00", "$0.00"],
      ["$2.30", "$0.00"],
    ]);
    expect(cells("Tokens per day, input and output")).toEqual([
      ["40K", "9K"],
      ["0", "0"],
      ["61K", "15K"],
    ]);
  });

  it("stacks the explorer's and the interpreter's spend over the runs' cost, and the Cost card and the models count it", async () => {
    const base = overview();
    const series = base.series.map((day, i) => ({ ...day, side_cost_usd: [0.1, 0.05, 0.3][i] as number }));
    const cost_by_model = [...base.cost_by_model, { model: "zai/glm-4.6", cost_usd: 0.2, sessions: 0 }];
    fakeApi(answer({ series, cost_by_model }));
    const first = renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Per day" });
    expect(cells("Cost per day, runs and the explorer and interpreter")).toEqual([
      ["$1.20", "$0.10"],
      ["$0.00", "$0.05"], // a day of no run: its side spend alone
      ["$2.30", "$0.30"],
    ]);
    const columns = tableOf("Cost per day, runs and the explorer and interpreter").getAllByRole("columnheader", { hidden: true });
    expect(columns.map((column) => column.textContent)).toEqual(["Label", "Runs", "Explorer and interpreter"]);
    const card = screen.getByRole("heading", { name: "Cost", level: 3 }).closest("article") as HTMLElement;
    expect(card).toHaveTextContent("$3.95");
    expect(card).toHaveTextContent("$0.50 per run · $0.45 explorer and interpreter");
    const model = within(screen.getByRole("list", { name: "Cost per model" })).getAllByRole("listitem")[2] as HTMLElement;
    expect(model).toHaveTextContent("zai/glm-4.6$0.20"); // no session count: the explorer or the interpreter only
    expect(screen.getByText(/A model's cost includes what the explorer and the interpreter spent on it\./)).toBeInTheDocument();
    first.unmount();

    fakeApi(answer({ series, totals: { runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0 } }));
    renderView(<OverviewPage />, "/");
    const quiet = (await screen.findByRole("heading", { name: "Cost", level: 3 })).closest("article") as HTMLElement;
    expect(quiet).toHaveTextContent("$0.45");
    expect(quiet).toHaveTextContent("$0.45 explorer and interpreter");
    expect(quiet).not.toHaveTextContent("no runs");
  });

  it("labels the days of the axis in UTC", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    const chart = await screen.findByRole("img", { name: "Cost per day, runs and the explorer and interpreter" });
    // the reader's locale orders the day and the month ("Nov 8" or "8 Nov"); the day itself is the UTC one
    expect(within(chart).getByText(/^(Nov 8|8 Nov)$/)).toBeInTheDocument();
    expect(within(chart).getByText(/^(Nov 10|10 Nov)$/)).toBeInTheDocument();
  });

  it("asks for a fortnight, and a choice goes to the URL and to the server", async () => {
    const asked = fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    expect(askedFor(asked.urls, "/api/overview")[0]?.searchParams.get("days")).toBe("14");
    expect(screen.getByLabelText("Window")).toHaveValue("14");
    fireEvent.change(screen.getByLabelText("Window"), { target: { value: "30" } });
    expect(window.location.search).toBe("?days=30");
    await waitFor(() => expect(askedFor(asked.urls, "/api/overview").some((url) => url.searchParams.get("days") === "30")).toBe(true));
    fireEvent.change(screen.getByLabelText("Window"), { target: { value: "14" } });
    expect(window.location.search).toBe(""); // the default is not written
  });

  it("reads a window from the URL, offers an unusual one, and ignores nonsense", async () => {
    const asked = fakeApi(answer());
    const first = renderView(<OverviewPage />, "/?days=45");
    await screen.findByRole("region", { name: "Totals" });
    expect(askedFor(asked.urls, "/api/overview")[0]?.searchParams.get("days")).toBe("45");
    expect(screen.getByRole("option", { name: "Last 45 days" })).toBeInTheDocument();
    first.unmount();
    const second = fakeApi(answer());
    renderView(<OverviewPage />, "/?days=999");
    await screen.findByRole("region", { name: "Totals" });
    expect(askedFor(second.urls, "/api/overview")[0]?.searchParams.get("days")).toBe("14");
  });

  it("lists the cost per model and explains the line for blocked runs", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    const list = await screen.findByRole("list", { name: "Cost per model" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("deepseek/flash");
    expect(rows[0]).toHaveTextContent("$2.50");
    expect(rows[0]).toHaveTextContent("12 sessions");
    expect(rows[1]).toHaveTextContent("(not itemised)");
    expect(rows[1]).toHaveTextContent("$1.00");
    expect(screen.getByText(/is the cost of blocked runs: abox records what they cost in total/)).toBeInTheDocument();
    expect(screen.queryByText(/the explorer and the interpreter spent/)).toBeNull(); // no side spend in the window
  });

  it("does not explain a line that is not there", async () => {
    fakeApi(answer({ cost_by_model: [{ model: "deepseek/flash", cost_usd: 2.5, sessions: 1 }] }));
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText("1 session")).toBeInTheDocument();
    expect(screen.queryByText(/is the cost of blocked runs/)).toBeNull();
  });

  it("lists the blocked runs by cause in words, with a way to the runs", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    const list = await screen.findByRole("list", { name: "Blocked runs by cause" });
    expect(within(list).getByText("tests failed")).toBeInTheDocument();
    expect(within(list).getByText("run budget")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "See the blocked runs" })).toHaveAttribute("href", "/runs?outcome=blocked");
  });

  it("says when nothing was blocked and when nothing was spent", async () => {
    fakeApi(answer({ blocked_classes: [], cost_by_model: [] }));
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText("No run was blocked in this window.")).toBeInTheDocument();
    expect(screen.getByText("No cost was recorded in this window.")).toBeInTheDocument();
  });

  it("draws a lane for each run in flight, and lists each one: its link, what it does, its cost", async () => {
    const runs = [
      liveRun({ run_id: "run-9", thread: "acme/api#9", project: "shop", cost_usd: 0.1 }),
      liveRun({ run_id: "run-12", thread: "acme/web#12", slot: 2, step: "delivering" }),
      liveRun({ run_id: "run-13", thread: "acme/web#13", slot: null, phase: "waiting", waiting: "run 12 is changing `src`", agents: [] }),
    ];
    fakeApi({ ...answer(), "/api/live": () => json(200, { ...IDLE, runs }) });
    renderView(<OverviewPage />, "/");
    const agents = (await screen.findByRole("heading", { name: "Agents" })).closest("section") as HTMLElement;
    expect(await within(agents).findByText("2 runs in flight, 1 waiting")).toBeInTheDocument();
    expect(within(agents).getByRole("img")).toHaveAttribute("data-figure", "above");
    expect(within(agents).getByRole("img")).toHaveAccessibleName(/^2 runs in flight, 1 waiting\. acme\/api#9 \(shop\): Building; acme\/web#12: Delivering the pull request;/);
    const rows = within(within(agents).getByRole("list", { name: "Runs in flight" })).getAllByRole("listitem");
    expect(within(rows[0] as HTMLElement).getByRole("link", { name: "acme/api#9 (shop)" })).toHaveAttribute("href", "/runs/run-9");
    expect(rows[0]).toHaveTextContent("Building$0.10");
    expect(rows[1]).toHaveTextContent("Delivering the pull request");
    expect(rows[2]).toHaveTextContent("Waiting: run 12 is changing src");
  });

  it("says how many runs it does not draw", async () => {
    const runs = Array.from({ length: 11 }, (_, n) => liveRun({ run_id: `run-${n}`, thread: `acme/api#${n}`, slot: n }));
    fakeApi({ ...answer(), "/api/live": () => json(200, { ...IDLE, slots: 11, runs }) });
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText("and 3 more runs")).toBeInTheDocument();
  });

  it("draws the dormant box when no run is in flight", async () => {
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    const agents = (await screen.findByRole("heading", { name: "Agents" })).closest("section") as HTMLElement;
    expect(await within(agents).findByText("Idle")).toBeInTheDocument();
    expect(within(agents).getByRole("img")).toHaveAccessibleName("No run is in flight. The agents are waiting.");
    expect(within(agents).queryByRole("list")).toBeNull();
  });

  it("says the box has no runs at all, and that a window has none", async () => {
    fakeApi({ ...answer({ totals: { runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0 } }), "/api/meta": () => json(200, { ...META, index: { ...META.index, runs: 0 } }) });
    const first = renderView(<OverviewPage />, "/");
    expect(await screen.findByText("No runs yet")).toBeInTheDocument();
    first.unmount();
    fakeApi(answer({ totals: { runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0 } }));
    renderView(<OverviewPage />, "/?days=7");
    expect(await screen.findByText("No runs in the last 7 days")).toBeInTheDocument();
    expect(screen.queryByText("No runs yet")).toBeNull();
  });

  it("shows an error, and the box being unreachable, without losing the window choice", async () => {
    fakeApi({ "/api/overview": () => json(500, { error: "index busy" }) });
    const first = renderView(<OverviewPage />, "/");
    expect(await screen.findByText("Could not read the overview")).toBeInTheDocument();
    expect(screen.getByText("index busy")).toBeInTheDocument();
    expect(screen.getByLabelText("Window")).toBeInTheDocument();
    first.unmount();
    fakeApi({ "/api/overview": () => new Response("", { status: 502 }) });
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText("The box does not answer")).toBeInTheDocument();
  });

  it("keeps the last answer on screen, and says so, when a refresh fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let fail = false;
    fakeApi({ "/api/overview": () => (fail ? json(500, { error: "index busy" }) : json(200, overview())) });
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    fail = true;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(await screen.findByText("Showing the last answer")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Totals" })).toBeInTheDocument();
  });

  it("polls every 5 seconds while the tab is visible", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    const before = askedFor(asked.urls, "/api/overview").length;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(askedFor(asked.urls, "/api/overview").length).toBeGreaterThan(before);
  });

  it("says above the runs what agentd waits for and what it warns, as abox status does, and nothing when all is well", async () => {
    fakeApi(answer({ waiting: "repo-host@1", warnings: ["no event source: agentd takes no new work"] }));
    const first = renderView(<OverviewPage />, "/");
    const banner = (await screen.findByText("agentd is waiting for a repo host (repo-host@1) and starts no work until then")).closest("[role=alert]") as HTMLElement;
    expect(within(banner).getByText("no event source: agentd takes no new work")).toBeInTheDocument();
    // while it waits, the banner leads to the page that adds the provider
    expect(within(banner).getByRole("link", { name: "Add one in Configuration > Extensions" })).toHaveAttribute("href", "/config/extensions");
    expect(banner.compareDocumentPosition(screen.getByRole("heading", { name: "Agents" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    first.unmount();
    fakeApi(answer({ warnings: ["no repo host"] }));
    const second = renderView(<OverviewPage />, "/");
    expect(await screen.findByText("Warnings from agentd")).toBeInTheDocument();
    expect(screen.getByText("no repo host")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add one in Configuration > Extensions" })).not.toBeInTheDocument();
    second.unmount();
    fakeApi(answer());
    renderView(<OverviewPage />, "/");
    await screen.findByRole("region", { name: "Totals" });
    expect(screen.queryByText(/agentd is waiting|Warnings from agentd/)).not.toBeInTheDocument();
  });

  it("on a box with no extension, says agentd waits for a harness and links to the page that adds one, paused or not", async () => {
    for (const paused of [false, true]) {
      fakeApi(answer({ paused, waiting: "agent-harness@1", warnings: ["This box has no repo host, so no work starts. Run sudo abox ext add github to add one"] }));
      const view = renderView(<OverviewPage />, "/");
      const banner = (await screen.findByText("agentd is waiting for a harness (agent-harness@1) and starts no work until then")).closest("[role=alert]") as HTMLElement;
      expect(within(banner).getByText("This box has no repo host, so no work starts. Run sudo abox ext add github to add one")).toBeInTheDocument();
      expect(within(banner).getByRole("link", { name: "Add one in Configuration > Extensions" })).toHaveAttribute("href", "/config/extensions");
      view.unmount();
    }
  });

  it("names the catalog's extensions that provide what agentd waits for, by id (in that order)", async () => {
    const extensions = [
      { id: "opencode", provides: ["agent-harness@1"] },
      { id: "claude-code", provides: ["agent-harness@1"] },
      { id: "github", provides: ["trigger@1", "repo-host@1"] },
    ].map((x) => ({ ...x, name: x.id, description: "", version: "1.0.0", configured: false, origin: "abox", options: {} }));
    fakeApi({
      ...answer({ waiting: "agent-harness@1" }),
      "/api/ops/ext.list": () => json(200, { id: "e".repeat(16), ok: true, result: { file: "/home/a/.config/abox/config.json", extensions } }),
    });
    renderView(<OverviewPage />, "/");
    const banner = (await screen.findByText(/agentd is waiting for a harness/)).closest("[role=alert]") as HTMLElement;
    expect(await within(banner).findByText(/: claude-code or opencode/)).toBeInTheDocument();
  });

  it("says when abox's default changed under a prompt of the admin's, and links to the prompts", async () => {
    const prompts = PROMPTS_JSON as OpPrompts;
    fakeApi({ ...answer(), "/api/ops/prompts.list": () => json(200, { id: "p".repeat(16), ok: true, result: prompts }) });
    renderView(<OverviewPage />, "/");
    expect(await screen.findByText("The abox default changed for your prompt run/correct")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "See what changed" })).toHaveAttribute("href", "/config/prompts");
  });

  it("says nothing of the prompts when no default changed under them, or when the box cannot list them", async () => {
    const prompts = PROMPTS_JSON as OpPrompts;
    const calm = { ...prompts, prompts: prompts.prompts.map((p) => ({ ...p, state: p.state === "yours, default changed" ? ("yours" as const) : p.state })) };
    for (const routes of [{ ...answer(), "/api/ops/prompts.list": () => json(200, { id: "p".repeat(16), ok: true, result: calm }) }, answer()]) {
      const asked = fakeApi(routes);
      const view = renderView(<OverviewPage />, "/");
      await screen.findByRole("region", { name: "Totals" });
      await waitFor(() => expect(asked).toContain("/api/ops/prompts.list"));
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(screen.queryByText(/abox's default changed/)).not.toBeInTheDocument();
      view.unmount();
    }
  });
});
