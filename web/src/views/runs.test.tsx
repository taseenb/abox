import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { fakeApi, IDLE, json } from "@/test-server";
import { liveRun, PROJECT_RUN, runRow } from "@/test-data";
import { askedFor, renderView } from "@/test-render";

import { RunsPage } from "./runs";

const page = (runs: ReturnType<typeof runRow>[], next: string | null = null) => () => json(200, { runs, next });
afterEach(() => vi.useRealTimers());

describe("RunsPage", () => {
  it("lists runs with a link, the outcome, the kind of stop, the duration, the cost and the tokens", async () => {
    fakeApi({
      "/api/runs": page([
        runRow(),
        runRow({ run_id: "run-2", thread: "acme/api#8", outcome: "blocked", block_class: "tests", reason: "tests failed: npm test exited 1", change: null, duration_s: 45, cost_usd: null, tokens: null, retried: true, kind: "correction", title: null }),
      ]),
    });
    renderView(<RunsPage />, "/runs");
    const table = await screen.findByRole("table", { name: "Runs" });
    expect(within(table).getByRole("link", { name: "acme/api#7" })).toHaveAttribute("href", "/runs/run-1");
    expect(within(table).getByRole("link", { name: "acme/api#8" })).toHaveAttribute("href", "/runs/run-2");
    expect(within(table).getByText("Fix the login redirect")).toBeInTheDocument();
    expect(within(table).getByText("delivered")).toBeInTheDocument();
    expect(within(table).getByText("blocked")).toBeInTheDocument();
    expect(within(table).getByText("tests failed")).toBeInTheDocument(); // the class, in words
    expect(within(table).getByText("tests failed: npm test exited 1")).toBeInTheDocument(); // the reason
    expect(within(table).getByText("retried")).toBeInTheDocument();
    expect(within(table).getByText("correction")).toBeInTheDocument();
    expect(within(table).getByText("2 m 40 s")).toBeInTheDocument();
    expect(within(table).getByText("45 s")).toBeInTheDocument();
    expect(within(table).getByText("$0.42")).toBeInTheDocument();
    expect(within(table).getByTitle("12,000 in, 3,400 out")).toHaveTextContent("15K");
    expect(within(table).getByText("#12")).toBeInTheDocument();
  });

  it("a run in flight says when its agents last did something (the live view's); a finished one does not", async () => {
    fakeApi({
      "/api/runs": page([runRow({ outcome: "running", duration_s: 30 }), runRow({ run_id: "run-2", thread: "acme/api#8" })]),
      "/api/live": () => json(200, { ...IDLE, runs: [liveRun({ last_activity_at: "2026-11-10T10:01:00Z" }), liveRun({ run_id: "run-2", last_activity_at: "2026-11-10T10:02:00Z" })] }),
    });
    renderView(<RunsPage />, "/runs");
    const table = await screen.findByRole("table", { name: "Runs" });
    const said = await within(table).findByText(/last activity/);
    expect(said.querySelector("time")).toHaveAttribute("datetime", "2026-11-10T10:01:00Z");
    expect(within(table).getAllByText(/last activity/)).toHaveLength(1);
  });

  it("asks the server for what the URL says, and shows the filters it was given", async () => {
    const asked = fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs?repo=acme%2Fapi&thread=acme%2Fapi%237&outcome=blocked&kind=correction&from=2026-11-01&to=2026-11-10&q=login&sort=cost");
    await screen.findByRole("table");
    const url = askedFor(asked.urls, "/api/runs")[0] as URL;
    expect(Object.fromEntries(url.searchParams)).toEqual({
      repo: "acme/api",
      thread: "acme/api#7",
      outcome: "blocked",
      kind: "correction",
      from: "2026-11-01",
      to: "2026-11-11", // the page's "to" day is included: the server's bound is the next one
      q: "login",
      sort: "cost",
      limit: "50",
    });
    expect(screen.getByLabelText("Repository")).toHaveValue("acme/api");
    expect(screen.getByLabelText("Thread")).toHaveValue("acme/api#7");
    expect(screen.getByLabelText("Outcome")).toHaveValue("blocked");
    expect(screen.getByLabelText("Kind")).toHaveValue("correction");
    expect(screen.getByLabelText("From (UTC day)")).toHaveValue("2026-11-01");
    expect(screen.getByLabelText("To (UTC day, included)")).toHaveValue("2026-11-10");
    expect(screen.getByLabelText("Contains")).toHaveValue("login");
    expect(screen.getByRole("columnheader", { name: "Cost" })).toHaveAttribute("aria-sort", "ascending");
    expect(screen.getByText("7 filters set")).toBeInTheDocument();
  });

  it("does not send what the server would refuse (a pasted link with junk in it)", async () => {
    const asked = fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs?sort=name&thread=%20%20&kind=other&from=yesterday");
    await screen.findByRole("table");
    expect(Object.fromEntries((askedFor(asked.urls, "/api/runs")[0] as URL).searchParams)).toEqual({ sort: "-started", limit: "50" });
  });

  it("writes a select's choice to the URL at once and asks again", async () => {
    const asked = fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "blocked" } });
    expect(window.location.search).toBe("?outcome=blocked");
    await waitFor(() => expect(askedFor(asked.urls, "/api/runs").some((url) => url.searchParams.get("outcome") === "blocked")).toBe(true));
  });

  it("writes the text fields when the form is submitted, not on every key", async () => {
    fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    fireEvent.change(screen.getByLabelText("Repository"), { target: { value: "acme/web" } });
    fireEvent.change(screen.getByLabelText("Thread"), { target: { value: "acme/web#9" } });
    fireEvent.change(screen.getByLabelText("Contains"), { target: { value: "a&b" } });
    expect(window.location.search).toBe("");
    fireEvent.click(screen.getByRole("button", { name: "Apply" }));
    expect(window.location.search).toBe("?repo=acme%2Fweb&thread=acme%2Fweb%239&q=a%26b");
  });

  it("sorts by a header and flips it on the second click, leaving the filters alone", async () => {
    fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs?outcome=blocked");
    await screen.findByRole("table");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    expect(window.location.search).toBe("?outcome=blocked&sort=-cost");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    expect(window.location.search).toBe("?outcome=blocked&sort=cost");
    fireEvent.click(screen.getByRole("button", { name: "Started" })); // a new column starts descending: the default, so it leaves the URL
    expect(window.location.search).toBe("?outcome=blocked");
  });

  it("loads the next page by its cursor and keeps the rows it has", async () => {
    const asked = fakeApi({
      "/api/runs": (url) =>
        url.searchParams.get("cursor") === null ? json(200, { runs: [runRow()], next: "c2" }) : json(200, { runs: [runRow({ run_id: "run-9", thread: "acme/api#9" })], next: null }),
    });
    renderView(<RunsPage />, "/runs");
    expect(await screen.findByText("acme/api#7")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("acme/api#9")).toBeInTheDocument();
    expect(screen.getByText("acme/api#7")).toBeInTheDocument();
    expect(askedFor(asked.urls, "/api/runs").map((url) => url.searchParams.get("cursor"))).toEqual([null, "c2"]);
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  });

  it("says the box has no runs when nothing is filtered, and offers to clear filters when something is", async () => {
    fakeApi({ "/api/runs": page([]) });
    const first = renderView(<RunsPage />, "/runs");
    expect(await screen.findByText("No runs yet")).toBeInTheDocument();
    first.unmount();
    renderView(<RunsPage />, "/runs?outcome=blocked&sort=cost");
    expect(await screen.findByText("No run matches these filters")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "Clear filters" })[0] as HTMLElement);
    expect(window.location.search).toBe("?sort=cost"); // the sort is a view, not a filter
  });

  it("shows the server's own message when the list cannot be read", async () => {
    fakeApi({ "/api/runs": () => json(400, { error: "q is too long" }) });
    renderView(<RunsPage />, "/runs");
    expect(await screen.findByText("Could not read the runs")).toBeInTheDocument();
    expect(screen.getByText("q is too long")).toBeInTheDocument();
  });

  it("names the tunnel, not a raw error, when the box does not answer", async () => {
    fakeApi({
      "/api/runs": () => {
        throw new TypeError("Failed to fetch");
      },
    });
    renderView(<RunsPage />, "/runs");
    expect(await screen.findByText("The box does not answer")).toBeInTheDocument();
    expect(screen.getByText(/Check the SSH tunnel/)).toBeInTheDocument();
  });

  it("keeps the focus in a text filter when Enter applies it, and shows the URL's value again on Back", async () => {
    fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    const input = screen.getByLabelText("Repository");
    await userEvent.type(input, "acme/web{Enter}");
    expect(window.location.search).toBe("?repo=acme%2Fweb");
    expect(screen.getByLabelText("Repository")).toBe(input);
    expect(input).toHaveFocus();
    window.history.back();
    await waitFor(() => expect(window.location.search).toBe(""));
    await waitFor(() => expect(input).toHaveValue(""));
  });

  it("a select or a date that applies at once replaces the history entry; a submitted text filter adds one", async () => {
    fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    const push = vi.spyOn(window.history, "pushState");
    fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "blocked" } });
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "correction" } });
    for (const typed of ["0002-11-01", "0020-11-01", "0202-11-01", "2026-11-01"]) fireEvent.change(screen.getByLabelText("From (UTC day)"), { target: { value: typed } });
    fireEvent.change(screen.getByLabelText("To (UTC day, included)"), { target: { value: "2026-11-09" } });
    expect(window.location.search).toBe("?outcome=blocked&kind=correction&from=2026-11-01&to=2026-11-09");
    expect(push).not.toHaveBeenCalled();
    await userEvent.type(screen.getByLabelText("Repository"), "acme/web{Enter}");
    expect(push).toHaveBeenCalledTimes(1);
    push.mockRestore();
  });

  it("does not count a filter the page would not send", async () => {
    fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs?kind=bogus&thread=%20");
    await screen.findByRole("table");
    expect(screen.getByText("No filters")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull();
  });

  it("keeps the rows on screen, and says so, when a refresh fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let fail = false;
    fakeApi({ "/api/runs": () => (fail ? json(500, { error: "index busy" }) : json(200, { runs: [runRow()], next: null })) });
    renderView(<RunsPage />, "/runs");
    expect(await screen.findByText("acme/api#7")).toBeInTheDocument();
    fail = true;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(await screen.findByText("Showing the last answer")).toBeInTheDocument();
    expect(screen.getByText("acme/api#7")).toBeInTheDocument();
  });

  it("polls every 5 seconds while the tab is visible", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = fakeApi({ "/api/runs": page([runRow()]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByText("acme/api#7");
    const before = askedFor(asked.urls, "/api/runs").length;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(askedFor(asked.urls, "/api/runs").length).toBeGreaterThan(before);
  });

  it("offers the repositories it has seen as suggestions for the filter", async () => {
    fakeApi({ "/api/runs": page([runRow(), runRow({ run_id: "r2", repo: "acme/web" })]) });
    renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    const options = [...document.querySelectorAll("#f-repos option")].map((option) => option.getAttribute("value"));
    expect(options).toEqual(["acme/api", "acme/web"]);
  });

  it("names a project run's project beside its thread, and offers each member as a repository; a plain run names none", async () => {
    fakeApi({ "/api/runs": page([runRow({ ...PROJECT_RUN, run_id: "run-p", thread: "acme/api#9" }), runRow()]) });
    renderView(<RunsPage />, "/runs");
    const table = await screen.findByRole("table", { name: "Runs" });
    expect(within(table).getByText("shop")).toHaveAttribute("title", "Project shop: acme/api, acme/web");
    expect(within(table).getAllByText("shop")).toHaveLength(1);
    const options = [...document.querySelectorAll("#f-repos option")].map((option) => option.getAttribute("value"));
    expect(options).toEqual(["acme/api", "acme/web"]);
  });

  it("filters by project: the URL's project goes to the server, and a run's project badge links to its filter", async () => {
    const asked = fakeApi({ "/api/runs": page([runRow({ ...PROJECT_RUN, run_id: "run-p", thread: "acme/api#9" })]) });
    renderView(<RunsPage />, "/runs?project=shop");
    const table = await screen.findByRole("table", { name: "Runs" });
    const url = askedFor(asked.urls, "/api/runs")[0] as URL;
    expect(url.searchParams.get("project")).toBe("shop");
    expect(screen.getByLabelText("Project")).toHaveValue("shop");
    expect(screen.getByText("1 filter set")).toBeInTheDocument();
    expect(within(table).getByRole("link", { name: "The runs of the project shop" })).toHaveAttribute("href", "/runs?project=shop");
    const options = [...document.querySelectorAll("#f-projects option")].map((option) => option.getAttribute("value"));
    expect(options).toEqual(["shop"]);
  });

  it("names each run's harness when the runs are on more than one; on one harness, none", async () => {
    const shown = {
      default: "opencode",
      harnesses: [
        { id: "opencode", name: "OpenCode", installed: true, default: true },
        { id: "claude-code", name: "Claude", installed: true, default: false },
      ],
    };
    fakeApi({
      "/api/runs": page([runRow({ harness: "opencode" }), runRow({ run_id: "run-c", thread: "acme/api#9", harness: "claude-code" })]),
      "/api/ops/harness.show": () => json(200, { id: "a".repeat(16), ok: true, result: shown }),
    });
    const { unmount } = renderView(<RunsPage />, "/runs");
    const table = await screen.findByRole("table", { name: "Runs" });
    expect(await within(table).findByText("Claude")).toHaveAttribute("title", "On the harness claude-code");
    expect(within(table).getByText("OpenCode")).toHaveAttribute("title", "On the harness opencode");
    unmount();

    const asked = fakeApi({ "/api/runs": page([runRow({ harness: "opencode" }), runRow({ run_id: "run-2", thread: "acme/api#8", harness: "opencode" })]) });
    renderView(<RunsPage />, "/runs");
    const one = await screen.findByRole("table", { name: "Runs" });
    expect(within(one).queryByText("OpenCode")).toBeNull();
    expect(askedFor(asked.urls, "/api/ops/harness.show")).toHaveLength(0);
  });

  it("renders a hostile title and reason as text", async () => {
    fakeApi({ "/api/runs": page([runRow({ title: "<img src=x onerror=alert(1)>", outcome: "blocked", block_class: "other", reason: "<script>alert(1)</script>" })]) });
    const { container } = renderView(<RunsPage />, "/runs");
    await screen.findByRole("table");
    expect(container.querySelector("img, script")).toBeNull();
    expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
  });
});
