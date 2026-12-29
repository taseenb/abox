import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { App } from "./app";
import { makeQueryClient } from "./lib/query";
import { runDetail, TRAIL_STATE } from "./test-data";
import { fakeApi, HEALTH, IDLE, json, sse } from "./test-server";

const renderApp = () =>
  render(
    <QueryClientProvider client={makeQueryClient()}>
      <App />
    </QueryClientProvider>,
  );

describe("the app, logged in", () => {
  it("shows the shell around the page of the URL, and the Health page's data", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    expect(await screen.findByRole("heading", { name: "Health" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Health" })).toHaveAttribute("aria-current", "page");
    const labels = within(screen.getByRole("navigation", { name: "Main" }))
      .getAllByRole("link")
      .map((link) => link.textContent);
    expect(labels.slice(labels.indexOf("Search"), labels.indexOf("Health") + 1)).toEqual(["Search", "Logs", "Health"]);
    expect(await screen.findByText("Nothing needs attention")).toBeInTheDocument();
    expect(screen.getByText("abox-agentd")).toBeInTheDocument();
    expect(screen.getByText("5.0 MB of 100.0 MB")).toBeInTheDocument();
    expect(screen.getByText(/12 runs, 5\.0 MB/)).toBeInTheDocument();
    expect(await screen.findByText(/abox 1\.2\.0-dev/)).toBeInTheDocument();
  });

  it("navigates between pages without a reload and keeps the nav in step", async () => {
    window.history.replaceState(null, "", "/");
    fakeApi({});
    renderApp();
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Health" }));
    expect(await screen.findByRole("heading", { name: "Health" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/health");
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));
    expect(await screen.findByRole("heading", { name: "Runs" })).toBeInTheDocument();
  });

  it("loads the editors' pages on demand, inside the shell (Configuration and Settings are chunks of their own)", async () => {
    window.history.replaceState(null, "", "/");
    fakeApi({});
    renderApp();
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Configuration" }));
    expect(await screen.findByRole("heading", { name: "Configuration" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/config/repos");
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Settings" }));
    expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/settings/providers");
  });

  it("sends /login to the overview once logged in", async () => {
    window.history.replaceState(null, "", "/login");
    fakeApi({});
    renderApp();
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/");
  });

  it("keeps Runs lit on a run's page, and says so for an unknown path", async () => {
    window.history.replaceState(null, "", "/runs/abc");
    fakeApi({ "/api/runs/abc": () => json(200, runDetail()), "/api/runs/abc/trail": () => json(200, { records: [], next: null, trail: TRAIL_STATE }) });
    const first = renderApp();
    expect(await screen.findByRole("heading", { name: "Fix the login redirect" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Runs" })).toHaveAttribute("aria-current", "page");
    first.unmount();
    window.history.replaceState(null, "", "/nope");
    renderApp();
    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("goes from the header's search box to the results, and from a result to the run at that record", async () => {
    window.history.replaceState(null, "", "/runs");
    fakeApi({
      "/api/search": () => json(200, { hits: [{ run_id: "run-1", ts: "2026-11-10T10:00:20Z", session: "ses_lead", kind: "tool", name: "shell", n: 12, snippet: "npm test failed" }], next: null }),
      "/api/runs/run-1": () => json(200, runDetail()),
      "/api/runs/run-1/trail": () => json(200, { records: [], next: null, trail: TRAIL_STATE }),
    });
    renderApp();
    await screen.findByRole("heading", { name: "Runs" });
    const input = screen.getByRole("searchbox", { name: "Search runs and trails" });
    fireEvent.change(input, { target: { value: "failed" } });
    fireEvent.submit(input.closest("form") as HTMLFormElement);
    expect(window.location.pathname + window.location.search).toBe("/search?q=failed");
    const hit = await screen.findByRole("link", { name: "run-1" });
    fireEvent.click(hit);
    expect(await screen.findByRole("heading", { name: "Fix the login redirect" })).toBeInTheDocument();
    expect(window.location.pathname + window.location.search).toBe("/runs/run-1?n=12");
  });

  it("shows idle, or the run that is being worked, with a link to it", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    const idle = renderApp();
    expect(await screen.findByText("Idle")).toBeInTheDocument();
    idle.unmount();
    fakeApi({
      "/api/live": () =>
        json(200, { ...IDLE, runs: [{ run_id: "2026-11-10T11-00Z-acme-web-7", source: "github", thread: "acme/web#7", repo: "acme/web", phase: "builder", change: null, started_at: null, cost_usd: 0.1, step: null, agents: [] }] }),
    });
    const one = renderApp();
    const status = await screen.findByText("Working on acme/web#7 · builder");
    expect(status.closest("a")).toHaveAttribute("href", "/runs/2026-11-10T11-00Z-acme-web-7");
    one.unmount();
    fakeApi({
      "/api/live": () =>
        json(200, {
          ...IDLE,
          runs: [
            { run_id: "r-12", source: "github", thread: "acme/web#12", repo: "acme/web", phase: "building", change: null, started_at: null, cost_usd: 0.1, step: null, agents: [] },
            { run_id: "r-7", source: "github", thread: "acme/api#7", repo: "acme/api", phase: "triaging", change: null, started_at: null, cost_usd: 0, step: null, agents: [] },
          ],
        }),
    });
    renderApp();
    const two = await screen.findByText("Working on 2 runs: acme/web#12, acme/api#7");
    expect(two.closest("a")).toBeNull();
  });

  it("says the restarts owed until the runs in flight are done, and a reload agentd refused", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({
      "/api/live": () =>
        json(200, {
          ...IDLE,
          restart_owed: ["abox-opencode.service", "docker (agents)"],
          reload_refused: "reload refused: /etc/abox/capacity.json is not valid JSON",
          runs: [{ run_id: "r-12", source: "github", thread: "acme/web#12", repo: "acme/web", phase: "building", change: null, started_at: null, cost_usd: 0.1, step: null, agents: [] }],
        }),
    });
    renderApp();
    expect(
      await screen.findByText(
        "Working on acme/web#12 · building · restart owed: abox-opencode.service, docker (agents) (1 run running) · " +
          "agentd: reload refused: /etc/abox/capacity.json is not valid JSON",
      ),
    ).toBeInTheDocument();
  });

  it("says the box is unreachable in the header when the live poll fails, and keeps the page", async () => {
    window.history.replaceState(null, "", "/health");
    let down = false;
    fakeApi({
      "/api/live": () => {
        if (down) throw new TypeError("Failed to fetch");
        return json(200, IDLE);
      },
    });
    const client = makeQueryClient();
    render(
      <QueryClientProvider client={client}>
        <App />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("Idle")).toBeInTheDocument();
    down = true;
    await client.refetchQueries({ queryKey: ["live"] });
    await waitFor(() => expect(screen.getByText("Not reachable")).toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Health" })).toBeInTheDocument();
  });

  it("signs out to the not-logged-in screen", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("heading", { name: "You are not logged in" })).toBeInTheDocument();
  });

  it("goes to the search page from the header search", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const input = screen.getByRole("searchbox", { name: "Search runs and trails" });
    fireEvent.change(input, { target: { value: "auth fail" } });
    fireEvent.submit(input.closest("form") as HTMLFormElement);
    expect(await screen.findByRole("heading", { name: "Search" })).toBeInTheDocument();
    expect(window.location.pathname + window.location.search).toBe("/search?q=auth%20fail");
  });

  it("collapses the sidebar, remembers it, and the drawer opens and closes", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    const first = renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const toggle = screen.getByRole("button", { name: "Collapse the sidebar" });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(toggle);
    expect(screen.getByRole("button", { name: "Expand the sidebar" })).toHaveAttribute("aria-expanded", "false");
    expect(window.localStorage.getItem("abox-web-sidebar")).toBe("collapsed");
    first.unmount();
    renderApp();
    expect(await screen.findByRole("button", { name: "Expand the sidebar" })).toBeInTheDocument();

    const open = screen.getByRole("button", { name: "Open menu" });
    fireEvent.click(open);
    expect(open).toHaveAttribute("aria-expanded", "true");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(open).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(open);
    fireEvent.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Runs" }));
    await screen.findByRole("heading", { name: "Runs" });
    expect(screen.getByRole("button", { name: "Open menu" })).toHaveAttribute("aria-expanded", "false");
  });

  it("leads the sidebar with the brand's badge and wordmark, a link home named abox, collapsed too", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const sidebar = document.getElementById("sidebar") as HTMLElement;
    const home = within(sidebar).getByRole("link", { name: "abox" });
    expect(home).toHaveAttribute("href", "/");
    expect(home.querySelector("svg.abox-badge")).not.toBeNull();
    expect(within(home).getByRole("img", { name: "abox" })).toBeInTheDocument(); // the wordmark
    fireEvent.click(screen.getByRole("button", { name: "Collapse the sidebar" }));
    expect(within(sidebar).getByRole("link", { name: "abox" })).toBeInTheDocument();
  });

  it("shows the badge in the header below the desktop width, where the sidebar is off screen: a link home", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const home = within(screen.getByRole("banner")).getByRole("link", { name: "abox" });
    expect(home).toHaveAttribute("href", "/");
    expect(home).toHaveClass("md:hidden"); // the sidebar's row carries the mark from md up
    expect(home.querySelector("svg.abox-badge")).not.toBeNull();
  });
});

describe("the shell: the drawer, the focus and the live status", () => {
  const openMenu = () => fireEvent.click(screen.getByRole("button", { name: "Open menu" }));

  it("does not open the drawer again when Back returns to the page it was opened on", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    openMenu();
    expect(screen.getByRole("button", { name: "Open menu" })).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Runs" }));
    await screen.findByRole("heading", { name: "Runs" });
    window.history.back();
    await screen.findByRole("heading", { name: "Health" });
    expect(screen.getByRole("button", { name: "Open menu" })).toHaveAttribute("aria-expanded", "false");
  });

  it("moves the focus into the drawer when it opens and back to its button when it is closed by hand", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    openMenu();
    expect(screen.getByRole("button", { name: "Close menu" })).toHaveFocus();
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.getByRole("button", { name: "Open menu" })).toHaveFocus());
    openMenu();
    fireEvent.click(screen.getByRole("button", { name: "Close menu" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Open menu" })).toHaveFocus());
  });

  it("makes the page behind an open drawer inert, and only then", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const behind = () => screen.getByRole("main").parentElement as HTMLElement; // the column with the header, the page and the footer
    expect(behind()).not.toHaveAttribute("inert");
    openMenu();
    expect(behind()).toHaveAttribute("inert");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(behind()).not.toHaveAttribute("inert");
  });

  it("takes the closed drawer out of the tab order below the desktop width (invisible there, as it is off screen)", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const sidebar = document.getElementById("sidebar") as HTMLElement;
    expect(sidebar.className).toContain("max-md:invisible");
    openMenu();
    expect(sidebar.className).not.toContain("max-md:invisible");
  });

  it("keeps the focus in the header search when Enter searches again on the search page", async () => {
    window.history.replaceState(null, "", "/search?q=first");
    fakeApi({});
    renderApp();
    const input = await screen.findByRole("searchbox", { name: "Search runs and trails" });
    expect(input).toHaveValue("first");
    input.focus();
    fireEvent.change(input, { target: { value: "second" } });
    fireEvent.submit(input.closest("form") as HTMLFormElement);
    await waitFor(() => expect(window.location.search).toBe("?q=second"));
    const after = screen.getByRole("searchbox", { name: "Search runs and trails" });
    expect(after).toBe(input); // the same element: a remount would have dropped the focus to the page
    expect(after).toHaveFocus();
    expect(after).toHaveValue("second");
  });

  it("keeps the age of the answer out of the live region, so a screen reader is not read it every second", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    const status = await screen.findByText("Idle");
    expect(status.closest('[role="status"]')).not.toBeNull();
    const age = await screen.findByText(/^updated /);
    expect(age.closest('[role="status"]')).toBeNull();
  });

  it("puts the focus on the page's main after a navigation, so a keyboard user starts at the new page", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));
    await screen.findByRole("heading", { name: "Runs" });
    expect(screen.getByRole("main")).toHaveFocus();
  });

  it("titles the tab after the page", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    await waitFor(() => expect(document.title).toBe("Health · abox-my-box · abox"));
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));
    await screen.findByRole("heading", { name: "Runs" });
    expect(document.title).toBe("Runs · abox-my-box · abox");
  });
});

describe("the header names the box", () => {
  const TOKEN = "t".repeat(43);
  const banner = () => screen.getByRole("banner");

  it("by its hostname when the link named none", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    expect(await within(banner()).findByText("abox-my-box")).toBeInTheDocument();
    expect(within(banner()).queryByRole("button", { name: /Switch to another box/ })).not.toBeInTheDocument();
  });

  it("by the client's name for it, from the link, before the hostname", async () => {
    window.history.replaceState(null, "", "/health#box=my-box&boxes=my-box:49381");
    fakeApi({ "/api/session": () => json(200, { authenticated: true, expires_at: "2026-11-10T20:00:00Z" }) });
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    expect(within(banner()).getByText("my-box")).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe("Health · my-box · abox"));
    expect(within(banner()).queryByText("abox-my-box")).not.toBeInTheDocument();
  });

  it("with a switcher that lists the boxes, marks this one, and links the others to abox web's switch service", async () => {
    window.history.replaceState(null, "", `/health#box=my-box&boxes=my-box:49381,vm:49382&switch=50123/${TOKEN}`);
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    fireEvent.click(within(banner()).getByRole("button", { name: "Box: my-box. Switch to another box" }));
    const list = within(banner()).getByRole("list", { name: "Boxes" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(within(items[0]!).getByText("my-box").closest("[aria-current]")).toHaveAttribute("aria-current", "true");
    expect(within(list).getByRole("link", { name: /vm/ })).toHaveAttribute("href", `http://127.0.0.1:50123/switch/${TOKEN}/vm`);
    expect(within(banner()).getByText(/asks for it in the terminal where abox web runs/)).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(within(banner()).queryByRole("list", { name: "Boxes" })).not.toBeInTheDocument();
  });

  it("lists connected boxes first, and a disconnected one muted, with its icon and no port", async () => {
    window.history.replaceState(null, "", `/health#box=my-box&boxes=attic:49383,my-box:49381,vm:49382&switch=50123/${TOKEN}&seen=1798223000&off=attic`);
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    fireEvent.click(within(banner()).getByRole("button", { name: "Box: my-box. Switch to another box" }));
    const items = within(within(banner()).getByRole("list", { name: "Boxes" })).getAllByRole("listitem");
    expect(items.map((item) => item.textContent)).toEqual(["my-box", "vm", "atticDisconnected"]);
    // it can be back: the link stays
    expect(within(items[2]!).getByRole("link")).toHaveClass("text-muted-foreground");
    expect(within(items[1]!).getByRole("link")).not.toHaveClass("text-muted-foreground");
    expect(within(banner()).getByRole("link", { name: "Manage boxes" })).toHaveAttribute("href", "/config/boxes");
  });

  it("without the switch service (abox web --detach), names the command that opens another box", async () => {
    window.history.replaceState(null, "", "/health#box=my-box&boxes=my-box:49381,vm:49382");
    fakeApi({});
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    fireEvent.click(within(banner()).getByRole("button", { name: "Box: my-box. Switch to another box" }));
    const list = within(banner()).getByRole("list", { name: "Boxes" });
    expect(within(list).queryByRole("link")).not.toBeInTheDocument();
    expect(within(banner()).getByText("abox -b NAME web")).toBeInTheDocument();
  });
});

describe("the Health page", () => {
  const open = async (view: Partial<typeof HEALTH>) => {
    window.history.replaceState(null, "", "/health");
    fakeApi({ "/api/health": () => json(200, { ...HEALTH, ...view }) });
    renderApp();
    await screen.findByRole("heading", { name: "Health" });
    await screen.findByText(/^Checked/); // the tabs show while it loads; the check's time comes with the data
  };

  it("lists the server's warnings, worst first, as warnings", async () => {
    await open({ warnings: ["abox-agentd.service is failed (failed).", "Memory is enabled but does not answer."] });
    const list = screen.getByRole("list", { name: "Warnings" });
    const items = within(list).getAllByRole("alert");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("abox-agentd.service is failed");
    expect(screen.queryByText("Nothing needs attention")).toBeNull();
  });

  it("shows standby, a rate limit, a model problem and an unpriced model", async () => {
    await open({
      paused: true,
      rate_limit: { until: "2026-11-10T12:30:00Z", attempts: 2, scope: null },
      model_problem: "no model is configured",
      models: null,
      unpriced_models: ["acme/new"],
      warnings: ["No price for acme/new: its cost shows as $0 and no cost limit applies to it."],
    });
    expect(screen.getByText("standby")).toBeInTheDocument();
    expect(screen.getByText(/2 attempts/)).toBeInTheDocument();
    expect(screen.getByText("no model is configured")).toBeInTheDocument();
    // said once, in the page's warnings
    expect(screen.getAllByText(/No price for acme\/new/)).toHaveLength(1);
  });

  it("shows the trail cap as a progress bar and flags write errors", async () => {
    await open({ trails: { files: 3, bytes: 50 * 1024 * 1024, errors: 4, max_bytes: 100 * 1024 * 1024, oldest: null } });
    expect(screen.getByRole("progressbar", { name: "Trail size against its cap" })).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getByText("4")).toBeInTheDocument();
  });

  it("reads a unit's start time in UTC, and shows the box's own text for a zone it cannot place", async () => {
    await open({
      units: [
        { name: "abox-agentd.service", active_state: "active", sub_state: "running", since: "Mon 2026-11-03 09:00:00 UTC" },
        { name: "abox-web.service", active_state: "active", sub_state: "running", since: "Mon 2026-11-03 09:00:05 CET" },
      ],
    });
    expect(screen.getByText("since Mon 2026-11-03 09:00:05 CET")).toBeInTheDocument();
    expect(screen.getAllByText(/ago$/).length).toBeGreaterThan(0); // the UTC one is relative
    expect(screen.queryByText(/since Mon 2026-11-03 09:00:00 UTC/)).toBeNull();
  });

  it("keeps the last answer on screen when a refresh fails, and says so", async () => {
    window.history.replaceState(null, "", "/health");
    let down = false;
    fakeApi({
      "/api/health": () => {
        if (down) throw new TypeError("Failed to fetch");
        return json(200, HEALTH);
      },
    });
    const client = makeQueryClient();
    render(
      <QueryClientProvider client={client}>
        <App />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("Nothing needs attention")).toBeInTheDocument();
    down = true;
    await client.refetchQueries({ queryKey: ["health"] });
    expect(await screen.findByText("Showing the last answer")).toBeInTheDocument();
    expect(screen.getByText("abox-agentd")).toBeInTheDocument(); // the stale data is still there
  });

  it("explains a failure to read it", async () => {
    window.history.replaceState(null, "", "/health");
    fakeApi({ "/api/health": () => json(500, { error: "health unavailable" }) });
    renderApp();
    // a server error is retried once (after the library's one-second delay) before the page gives up
    expect(await screen.findByText("Could not read the health of the box")).toBeInTheDocument();
    expect(screen.getByText("health unavailable")).toBeInTheDocument();
  });
});

describe("ask, in the panel and on its page", () => {
  it("shows one thread in both: asked in either, cleared in either, never stored; the header's button is gone on the page", async () => {
    window.history.replaceState(null, "", "/");
    const answer = (text: string) => ({ text, model: "acme/model-large", costUSD: 0, unpriced: true });
    let n = 0;
    // abox.ask_stream: its pieces, the answer, the end
    fakeApi({
      "/api/stream/abox.ask_stream": () => {
        n += 1;
        return sse([["delta", "Answer "], ["delta", `${n}.`], ["answer", answer(`Answer ${n}.`)], ["end", { reason: "done" }]]);
      },
    });
    renderApp();
    await screen.findByRole("heading", { name: "Overview" });
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    let sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    fireEvent.change(within(sheet).getByRole("textbox", { name: "Question" }), { target: { value: "asked in the panel" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Ask" }));
    expect(await within(sheet).findByText("Answer 1.")).toBeInTheDocument();

    fireEvent.click(within(sheet).getByRole("link", { name: "Open as a page" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Ask abox" })).toBeInTheDocument();
    // the question box takes the focus, after the shell's own move to the page's main
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Question" })).toHaveFocus());
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: "Ask abox" })).toBeNull();
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Ask" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByText("asked in the panel")).toBeInTheDocument();
    expect(screen.getByText("Answer 1.")).toBeInTheDocument();
    fireEvent.change(screen.getByRole("textbox", { name: "Question" }), { target: { value: "asked on the page" } });
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Question" }), { key: "Enter" });
    expect(await screen.findByText("Answer 2.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("link", { name: "Overview" }));
    await screen.findByRole("heading", { name: "Overview" });
    fireEvent.click(screen.getByRole("button", { name: "Ask abox" }));
    sheet = await screen.findByRole("dialog", { name: "Ask abox" });
    expect(within(sheet).getByText("asked on the page")).toBeInTheDocument();
    expect(within(sheet).getByText("Answer 1.")).toBeInTheDocument();
    expect([window.localStorage.length, window.sessionStorage.length]).toEqual([0, 0]);
    fireEvent.click(within(sheet).getByRole("button", { name: "Clear" }));
    fireEvent.click(within(sheet).getByRole("link", { name: "Open as a page" }));
    expect(await screen.findByText("Ask about abox or this box")).toBeInTheDocument();
    expect(screen.queryByText("Answer 2.")).toBeNull();
    // the page's chunk is here now: the focus still ends in the question box
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Question" })).toHaveFocus());
  });

  it("has no header button on the page with a trailing slash either (/ask/)", async () => {
    window.history.replaceState(null, "", "/ask/");
    fakeApi({});
    renderApp();
    expect(await screen.findByRole("heading", { level: 1, name: "Ask abox" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ask abox" })).toBeNull();
  });
});
