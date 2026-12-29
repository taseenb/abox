import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { TrailRecord } from "@api/types";

import { fakeApi, HEALTH, IDLE, json, OTHER_LIVE_WORDS } from "@/test-server";
import { liveRun, PROJECT_RUN, runDetail, trailRecord, TRAIL_STATE } from "@/test-data";
import { askedFor, renderRoute } from "@/test-render";

import { RunDetailPage } from "./run-detail";

afterEach(() => vi.useRealTimers());

const trailPage = (records: TrailRecord[], next: string | null = null) => () => json(200, { records, next, trail: TRAIL_STATE });
/** What the list of the trail asked for: the replay reads what it needs by itself, by kind. */
const listed = (urls: URL[]) => askedFor(urls, "/api/runs/run-1/trail").filter((url) => !["tool", "tree", "files", "synthetic"].includes(url.searchParams.get("kind") ?? ""));
const open = (url = "/runs/run-1") => renderRoute("/runs/:runId", <RunDetailPage />, url);
const HEADING = "Fix the login redirect";
const THREAD = "acme/api#7 (github.com)";

const RECORDS: TrailRecord[] = [
  trailRecord(1, { kind: "session", model: "deepseek/flash", title: "Fix the login redirect", preview: undefined }),
  trailRecord(2, { kind: "user", chars: 900, preview: "Please fix the redirect after login." }),
  trailRecord(3, { kind: "synthetic", source: "memory", chars: 1500 }),
  trailRecord(4, { kind: "assistant", preview: "I will read the router first." }),
  trailRecord(5, { kind: "tool", name: "shell", status: "completed", duration_ms: 1400, input_preview: "npm test", output_preview: "ok 12 tests\nall passed", output_chars: 22 }),
  trailRecord(6, { kind: "tool", name: "subagent", status: "completed", input_preview: "builder: implement", child: "ses_build" }),
  trailRecord(7, { kind: "shell", command_preview: "git status", output_preview: "clean" }),
  trailRecord(8, { kind: "idle", outcome: "succeeded" }),
];

describe("RunDetailPage: the summary", () => {
  it("says a handoff in plain words, with the ledger's own beside it", async () => {
    const stages = [{ ts: "2026-11-10T10:00:00.000Z", stage: "run_started", fields: {} }, { ts: "2026-11-10T10:01:00.000Z", stage: "rotated", fields: { number: 2 } }];
    fakeApi({ "/api/runs/run-1": () => json(200, { ...runDetail(), stages }), "/api/runs/run-1/trail": trailPage([]) });
    open();
    const [started, handoff] = within(await screen.findByRole("list", { name: "Ledger stages" })).getAllByRole("listitem");
    expect(started).toHaveTextContent("run_started");
    expect(handoff).toHaveTextContent("handed off to session 2");
    expect(handoff).toHaveTextContent("ledger: rotated");
  });

  it("says the run in its providers' words: GitHub's by default, another provider's when it gave them", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "change-merged", retried: true })), "/api/runs/run-1/trail": trailPage([]) });
    const { unmount } = open();
    expect(await screen.findByText("pull request merged")).toBeInTheDocument();
    expect(screen.getAllByText("Pull request").length).toBeGreaterThan(0);
    expect(screen.getByText("retried").closest("[data-tone]")).toHaveAttribute("title", "A later run exists on this issue");
    unmount();
    fakeApi({
      "/api/live": () => json(200, { ...IDLE, words: OTHER_LIVE_WORDS }),
      "/api/runs/run-1": () => json(200, runDetail({}, { source: "forge", thread: "acme/api!7", outcome: "change-merged", retried: true })),
      "/api/runs/run-1/trail": trailPage([]),
    });
    open();
    expect(await screen.findByText("merge request merged")).toBeInTheDocument();
    expect(screen.getAllByText("Merge request").length).toBeGreaterThan(0);
    expect(screen.getByText("retried").closest("[data-tone]")).toHaveAttribute("title", "A later run exists on this ticket");
    expect(screen.queryAllByText(/pull request|\bissue\b/i)).toEqual([]);
  });

  it("shows the run, its totals, its checks, its review and its sessions", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open();
    expect(await screen.findByRole("heading", { name: HEADING })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: THREAD })).toBeInTheDocument();
    expect(screen.getByText("delivered")).toBeInTheDocument();
    expect(screen.getByText("$0.42")).toBeInTheDocument();
    const summary = within(screen.getByRole("region", { name: "Summary" }));
    expect(summary.getByText("2 m 40 s")).toBeInTheDocument();
    expect(screen.getByText("12K in · 3K out")).toBeInTheDocument();
    expect(screen.getByText("passed")).toBeInTheDocument();
    expect(screen.getByText("npm test")).toBeInTheDocument();
    expect(screen.getByText("exit 0")).toBeInTheDocument();
    expect(screen.getByText("approved")).toBeInTheDocument();
    const sessions = within(screen.getByRole("region", { name: "Agents' sessions" }));
    expect(sessions.getByText("lead")).toBeInTheDocument();
    expect(sessions.getByText("builder")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "all runs on this thread" })).toHaveAttribute("href", "/runs?thread=acme%2Fapi%237");
    const pr = screen.getByRole("link", { name: /#12/ });
    expect(pr).toHaveAttribute("href", "https://github.com/acme/api/pull/12");
    expect(pr).toHaveAttribute("target", "_blank");
    expect(pr).toHaveAttribute("rel", "noreferrer noopener");
  });

  it("says a project run's project and its repositories; a plain run says neither", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { ...PROJECT_RUN, title: null })), "/api/runs/run-1/trail": trailPage([]) });
    const { unmount } = open();
    expect(await screen.findByText("A run on the project shop (acme/api, acme/web).")).toBeInTheDocument();
    const summary = screen.getByRole("region", { name: "Summary" });
    expect(within(summary).getByText("Project")).toBeInTheDocument();
    expect(within(summary).getByText("shop")).toBeInTheDocument();
    expect(within(summary).getByText("acme/web")).toBeInTheDocument();
    unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { title: null })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    expect(await screen.findByText("A run on acme/api.")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Summary" })).queryByText("Project")).toBeNull();
  });

  it("says the harness the run started on; a run from before says none", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { harness: "claude-code" })), "/api/runs/run-1/trail": trailPage([]) });
    const { unmount } = open();
    const summary = await screen.findByRole("region", { name: "Summary" });
    expect(within(summary).getByText("Harness")).toBeInTheDocument();
    expect(await within(summary).findByText("claude-code")).toBeInTheDocument();
    unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, {})), "/api/runs/run-1/trail": trailPage([]) });
    open();
    const before = await screen.findByRole("region", { name: "Summary" });
    expect(await within(before).findByText("Harness")).toBeInTheDocument();
    expect(within(before).queryByText("claude-code")).toBeNull();
  });

  it("links a pull request only when it is a web address", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ change_url: "javascript:alert(1)" })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    await screen.findByRole("heading", { name: HEADING });
    expect(screen.queryByRole("link", { name: /alert/ })).toBeNull();
    expect(screen.getByText("javascript:alert(1)")).toBeInTheDocument();
  });

  it("says why a blocked run stopped, from the ledger's own words, and what is missing from its totals", async () => {
    const reason = "tests failed: " + "npm test exited 1; ".repeat(20);
    fakeApi({
      "/api/runs/run-1": () =>
        json(
          200,
          runDetail(
            { stages: [{ ts: "2026-11-10T10:02:30Z", stage: "blocked", fields: { reason } }], caveat: "builder has tokens but no price", tests: { status: "failed", validation: [{ command: "npm test", code: 1, ms: 900 }] } },
            { outcome: "blocked", block_class: "tests", reason: reason.slice(0, 40), change: null },
          ),
        ),
      "/api/runs/run-1/trail": trailPage([]),
    });
    open();
    expect(await screen.findByText("Why it stopped")).toBeInTheDocument();
    expect(screen.getAllByText(/tests failed: npm test exited 1;/).length).toBeGreaterThan(0);
    expect(screen.getByText("The totals are not complete")).toBeInTheDocument();
    expect(screen.getByText("builder has tokens but no price")).toBeInTheDocument();
    expect(screen.getByText("exit 1")).toBeInTheDocument();
    expect(screen.getByText("tests failed")).toBeInTheDocument();
  });

  it("flags an unpriced session", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({ sessions: [{ id: "s", agent: "builder", parent: null, model: "x/y", variant: null, started_at: null, ended_at: null, cost_usd: 0, tokens: { input: 10, output: 1, reasoning: 0, cache_read: 0, cache_write: 0 }, unpriced: true }] })),
      "/api/runs/run-1/trail": trailPage([]),
    });
    open();
    expect(await screen.findByText("unpriced")).toBeInTheDocument();
  });

  it("shows a block's class and the steps agentd wrote under the reason", async () => {
    const recover = "What this means: the provider refused the key.\nRecover: abox secret set opencode/api_key, then comment /abox.";
    fakeApi({
      "/api/runs/run-1": () =>
        json(200, runDetail({ stages: [{ ts: "2026-11-10T10:02:30Z", stage: "blocked", fields: { reason: "session failed: auth (HTTP 401): bad key", class: "provider-auth", recover } }] }, { outcome: "blocked", block_class: "provider-auth", reason: "session failed: auth (HTTP 401): bad key", change: null })),
      "/api/runs/run-1/trail": trailPage([]),
    });
    open();
    const alert = (await screen.findByText("Why it stopped")).closest("[role=alert]") as HTMLElement;
    expect(within(alert).getByText("session failed: auth (HTTP 401): bad key")).toBeInTheDocument();
    expect(within(alert).getByText("provider-auth")).toBeInTheDocument();
    expect(within(alert).getByText("What to do")).toBeInTheDocument();
    expect(within(alert).getByText(/Recover: abox secret set opencode\/api_key/)).toHaveTextContent(recover.replace("\n", " "), { normalizeWhitespace: true });
  });

  it("an older blocked line, with no steps: the reason and the class only", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({ stages: [{ ts: "2026-11-10T10:02:30Z", stage: "blocked", fields: { reason: "stopped by user" } }] }, { outcome: "blocked", block_class: "stopped", reason: "stopped by user", change: null })),
      "/api/runs/run-1/trail": trailPage([]),
    });
    open();
    const alert = (await screen.findByText("Why it stopped")).closest("[role=alert]") as HTMLElement;
    expect(within(alert).getByText("stopped")).toBeInTheDocument();
    expect(within(alert).queryByText("What to do")).toBeNull();
  });

  it("a short id that names several runs lists them as links", async () => {
    const ids = ["20261219090000000-aaaaaaaa", "20261101100000000-aaaaaaaa"];
    fakeApi({ "/api/runs/aaaaaaaa": () => json(409, { error: `aaaaaaaa matches 2 runs: ${ids.join(", ")}. Name the full id`, matches: ids }) });
    open("/runs/aaaaaaaa");
    expect(await screen.findByText("Several runs end with this id")).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "The runs it matches" });
    expect(within(list).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual(ids.map((id) => `/runs/${id}`));
  });

  it("says there is no such run for a 404, and shows other failures", async () => {
    fakeApi({ "/api/runs/nope": () => json(404, { error: "no such run" }) });
    const first = open("/runs/nope");
    expect(await screen.findByText("There is no such run")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All runs" })).toHaveAttribute("href", "/runs");
    first.unmount();
    fakeApi({ "/api/runs/run-1": () => json(500, { error: "index busy" }) });
    open();
    expect(await screen.findByText("Could not read this run")).toBeInTheDocument();
    expect(screen.getByText("index busy")).toBeInTheDocument();
  });
});

describe("RunDetailPage: the agents' row", () => {
  const agents = async () => (await screen.findByRole("heading", { name: "Agents" })).closest("section") as HTMLElement;

  it("shows a finished run's record: the agents that worked on it and the pull request it delivered, as a still lane", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open();
    const row = await agents();
    expect(within(row).getByText("The triager, the lead, the builder and the reviewer worked on it")).toBeInTheDocument();
    expect(within(row).getByRole("img")).toHaveAccessibleName("acme/api#7: The triager, the lead, the builder and the reviewer worked on it");
    expect(within(row).queryByText("acme/api#7")).toBeNull();
  });

  it("says when no agent worked on a run (blocked before its agents started)", async () => {
    const detail = runDetail({ stages: [{ ts: "2026-11-10T10:00:00Z", stage: "blocked", fields: {} }], sessions: [] }, { outcome: "blocked", review_rounds: null, change: null });
    fakeApi({ "/api/runs/run-1": () => json(200, detail), "/api/runs/run-1/trail": trailPage([]) });
    open();
    expect(within(await agents()).getByText("No agent worked on it")).toBeInTheDocument();
  });

  it("follows the live phase while the run is in flight", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "running" })),
      "/api/runs/run-1/trail": trailPage([]),
      "/api/live": () => json(200, { ...IDLE, runs: [liveRun()] }),
    });
    open();
    expect(await within(await agents()).findByText("Building")).toBeInTheDocument();
    expect(within(await agents()).queryByText(/last activity/)).toBeNull();
  });

  it("says when the live run's agents last did something", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "running" })),
      "/api/runs/run-1/trail": trailPage([]),
      "/api/live": () => json(200, { ...IDLE, runs: [liveRun({ last_activity_at: "2026-11-10T10:01:30Z" })] }),
    });
    open();
    const said = await within(await agents()).findByText(/last activity/);
    expect(said.querySelector("time")).toHaveAttribute("datetime", "2026-11-10T10:01:30Z");
  });
});

describe("RunDetailPage: the timeline", () => {
  it("interleaves the ledger's stages with the trail, in time order, and shows each kind of record", async () => {
    fakeApi({
      "/api/runs/run-1": () =>
        json(
          200,
          runDetail({
            stages: [
              { ts: "2026-11-10T10:00:00Z", stage: "triage_started", fields: { thread: "acme/api#7" } },
              { ts: "2026-11-10T10:00:30Z", stage: "run_finished", fields: { verdict: "delivered" } },
            ],
          }),
        ),
      "/api/runs/run-1/trail": trailPage(RECORDS),
    });
    open();
    const list = await screen.findByRole("list", { name: "Trail" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(10); // 8 records and 2 stages
    expect(rows[0]).toHaveTextContent("triage_started");
    expect(rows[9]).toHaveTextContent("run_finished");
    expect(within(list).getByText(/Agent's session started/)).toBeInTheDocument();
    expect(within(list).getByText("Please fix the redirect after login.")).toBeInTheDocument();
    expect(within(list).getByText("Injected context")).toBeInTheDocument();
    expect(within(list).getByText(/content not stored/)).toBeInTheDocument();
    expect(within(list).getByText("I will read the router first.")).toBeInTheDocument();
    expect(within(list).getByText("npm test")).toBeInTheDocument();
    expect(within(list).getByText("git status")).toBeInTheDocument();
    expect(within(list).getByText("succeeded")).toBeInTheDocument();
    expect(rows[1]).toHaveTextContent("+11 s"); // a record's time is its offset into the run
  });

  it("folds a tool's multi-line output and opens it in place, as text", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    const { container } = open();
    const summary = await screen.findByText(/output, 22 characters/);
    const details = summary.closest("details") as HTMLDetailsElement;
    expect(details.open).toBe(false);
    fireEvent.click(summary);
    expect(details.open).toBe(true);
    expect(within(details).getByText(/all passed/)).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
  });

  it("renders hostile record text as text, and copes with a record of a kind it does not know and with missing fields", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail()),
      "/api/runs/run-1/trail": trailPage([
        trailRecord(1, { kind: "assistant", preview: "<img src=x onerror=alert(1)>", tokens: "not an object", duration_ms: "slow", cost_usd: null }),
        trailRecord(2, { kind: "hologram", odd: { deep: 1 } }),
        trailRecord(3, { kind: "tool" }),
        trailRecord(4, { kind: "truncated", reason: "run-cap" }),
        trailRecord(5, { kind: "assistant", agent: null, session: "ses_x" }),
      ]),
    });
    const { container } = open();
    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
    expect(screen.getByText(/which this page does not know how to show/)).toBeInTheDocument();
    expect(screen.getByText(/reached its size cap/)).toBeInTheDocument();
  });

  it("a session or kind chosen from the lists replaces the history entry", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open();
    await screen.findByRole("list", { name: "Trail" });
    const push = vi.spyOn(window.history, "pushState");
    fireEvent.change(screen.getByLabelText("Agent's session"), { target: { value: "ses_build" } });
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "tool" } });
    expect(window.location.search).toBe("?session=ses_build&kind=tool");
    expect(push).not.toHaveBeenCalled();
    push.mockRestore();
  });

  it("filters by session and by kind through the URL, and hides the ledger while it is narrowed", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open();
    await screen.findByRole("list", { name: "Trail" });
    fireEvent.change(screen.getByLabelText("Agent's session"), { target: { value: "ses_build" } });
    expect(window.location.search).toBe("?session=ses_build");
    fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "tool" } });
    expect(window.location.search).toBe("?session=ses_build&kind=tool");
    await waitFor(() => {
      const last = askedFor(asked.urls, "/api/runs/run-1/trail").at(-1) as URL;
      expect(last.searchParams.get("session")).toBe("ses_build");
      expect(last.searchParams.get("kind")).toBe("tool");
    });
    expect(screen.getByText(/The ledger stages are hidden/)).toBeInTheDocument();
    expect(screen.queryByText("triage_started")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(window.location.search).toBe("");
  });

  it("'Show its trail' on a session, and 'open its session' on a subagent call, narrow the trail to that session", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open();
    await screen.findByRole("list", { name: "Trail" });
    fireEvent.click(screen.getAllByRole("button", { name: "Show its trail" })[1] as HTMLElement);
    expect(window.location.search).toBe("?session=ses_build");
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    fireEvent.click(await screen.findByRole("button", { name: "open its session" }));
    expect(window.location.search).toBe("?session=ses_build");
  });

  it("a timeline lane's name narrows the trail to its session", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open();
    await screen.findByRole("list", { name: "Trail" });
    fireEvent.click(within(screen.getByRole("list", { name: "Timeline lanes" })).getByRole("button", { name: "builder" }));
    expect(window.location.search).toBe("?session=ses_build");
  });

  it("searches inside the run when the form is submitted and marks the matches", async () => {
    const asked = fakeApi({
      "/api/runs/run-1": () => json(200, runDetail()),
      "/api/runs/run-1/trail": (url) => json(200, { records: url.searchParams.get("q") === "redirect" ? [RECORDS[1] as TrailRecord] : RECORDS, next: null, trail: TRAIL_STATE }),
    });
    open();
    await screen.findByRole("list", { name: "Trail" });
    fireEvent.change(screen.getByLabelText("Find in this run"), { target: { value: "redirect" } });
    expect(window.location.search).toBe(""); // not on every key
    fireEvent.click(screen.getByRole("button", { name: "Find" }));
    expect(window.location.search).toBe("?q=redirect");
    await waitFor(() => expect(askedFor(asked.urls, "/api/runs/run-1/trail").some((url) => url.searchParams.get("q") === "redirect")).toBe(true));
    await screen.findByText("redirect", { selector: "mark" });
    expect(screen.getAllByRole("listitem").filter((item) => item.id.startsWith("record-"))).toHaveLength(1);
  });

  it("says when nothing matches", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open("/runs/run-1?q=zzz");
    expect(await screen.findByText("No record matches")).toBeInTheDocument();
  });

  it("loads the trail by cursor", async () => {
    const asked = fakeApi({
      "/api/runs/run-1": () => json(200, runDetail()),
      "/api/runs/run-1/trail": (url) =>
        url.searchParams.get("cursor") === null ? json(200, { records: [RECORDS[1] as TrailRecord], next: "2", trail: TRAIL_STATE }) : json(200, { records: [RECORDS[3] as TrailRecord], next: null, trail: TRAIL_STATE }),
    });
    open();
    expect(await screen.findByText("Please fix the redirect after login.")).toBeInTheDocument();
    expect(screen.queryByText("run_finished")).toBeNull(); // the ledger's end is not placed before the trail's end is known
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("I will read the router first.")).toBeInTheDocument();
    expect(listed(asked.urls).map((url) => url.searchParams.get("cursor"))).toEqual([null, "2"]);
    expect(await screen.findByText("run_finished")).toBeInTheDocument();
  });

  it("starts a few records before the one a link points at, marks it, and offers the start", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS.slice(2)) });
    open("/runs/run-1?n=8");
    await screen.findByRole("list", { name: "Trail" });
    expect((listed(asked.urls)[0] as URL).searchParams.get("cursor")).toBe("2"); // 8 - 1 - 5
    const target = document.getElementById("record-8") as HTMLElement;
    expect(target).toHaveAttribute("aria-current", "location");
    expect(screen.queryByText("triage_started")).toBeNull(); // the ledger before the first record shown is not placed
    expect(screen.getByText(/Showing the trail from record 3/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Show it from the start" }));
    expect(window.location.search).toBe("");
  });
});

describe("RunDetailPage: where the list starts", () => {
  it("shows the whole trail from the start for a record near it (no cursor, the ledger's first stages, no 'from record' note)", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open("/runs/run-1?n=3");
    const list = await screen.findByRole("list", { name: "Trail" });
    expect(listed(asked.urls)[0]?.searchParams.get("cursor")).toBeNull(); // 3 - 1 - 5 is before the start
    expect(within(list).getAllByRole("listitem")[0]).toHaveTextContent("triage_started"); // the stage before record 1 is there
    expect(screen.queryByText(/Showing the trail from record/)).toBeNull();
    expect(document.getElementById("record-3")).toHaveAttribute("aria-current", "location");
  });

  it("does not take a blank search for a search (the server refuses an empty one)", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS) });
    open("/runs/run-1?q=%20%20");
    await screen.findByRole("list", { name: "Trail" });
    expect(askedFor(asked.urls, "/api/runs/run-1/trail").every((url) => !url.searchParams.has("q"))).toBe(true);
    expect(screen.queryByText(/The ledger stages are hidden/)).toBeNull();
  });

  it("names the tunnel when the box does not answer for the trail", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail()),
      "/api/runs/run-1/trail": () => {
        throw new TypeError("Failed to fetch");
      },
    });
    open();
    expect(await screen.findByText("The box does not answer")).toBeInTheDocument();
    expect(screen.getByText(/Check the SSH tunnel/)).toBeInTheDocument();
  });
});

describe("RunDetailPage: states of the trail", () => {
  it("draws the timeline and the change's files from the ledger when the trail and the diff were pruned", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })),
      "/api/runs/run-1/diff": () => json(200, { run_id: "run-1", stored: false, truncated: false, reason: "pruned", files: 2, added: 14, removed: 3, text: "" }),
    });
    open();
    const lanes = within(await screen.findByRole("list", { name: "Timeline lanes" }));
    expect(lanes.getByRole("img", { name: /^lead: 2 m 15 s/ })).toBeInTheDocument();
    expect(lanes.getByRole("img", { name: /^builder: 1 m 10 s/ })).toBeInTheDocument();
    expect(lanes.queryByRole("button")).toBeNull();
    expect(await screen.findByText("The text was deleted when the trail was pruned.")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Changed files" })).getByText("src/login.ts")).toBeInTheDocument();
  });

  it("says the trail was removed by retention, with the number of days kept", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })) });
    open();
    expect(await screen.findByText("This run's trail was removed")).toBeInTheDocument();
    expect(await screen.findByText(/kept for 30 days/)).toBeInTheDocument();
  });

  it("still shows the ledger's stages when the trail is gone: the notice says they are what remains", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })) });
    open();
    await screen.findByText("This run's trail was removed");
    const stages = within(screen.getByRole("list", { name: "Ledger stages" })).getAllByRole("listitem");
    expect(stages).toHaveLength(3); // the three stages of the default run
    expect(screen.getByRole("heading", { name: "Ledger stages" })).toBeInTheDocument();
  });

  it("shows the stages of a run that never had a trail", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "missing", records: 0, bytes: 0, truncated: false } })) });
    open();
    await screen.findByText("This run has no trail");
    expect(within(screen.getByRole("list", { name: "Ledger stages" })).getAllByRole("listitem")).toHaveLength(3);
  });

  it("says a run has no trail, and warns when the writer is failing", async () => {
    fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "missing", records: 0, bytes: 0, truncated: false } })),
      "/api/health": () => json(200, { ...HEALTH, trails: { ...HEALTH.trails, errors: 3 } }),
    });
    open();
    expect(await screen.findByText("This run has no trail")).toBeInTheDocument();
    expect(await screen.findByText("Trail writing is failing")).toBeInTheDocument();
  });

  it("does not warn about the writer when it has had no errors", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "missing", records: 0, bytes: 0, truncated: false } })) });
    open();
    await screen.findByText("This run has no trail");
    await waitFor(() => expect(asked).toContain("/api/health")); // the page asked, and the answer says 0 errors
    await waitFor(() => expect(screen.queryByText("Loading…")).toBeNull());
    expect(screen.queryByText("Trail writing is failing")).toBeNull();
  });

  it("does not ask about the writer for a trail removed by retention", async () => {
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })) });
    open();
    await screen.findByText("This run's trail was removed");
    expect(asked).not.toContain("/api/health");
    expect(asked).not.toContain("/api/runs/run-1/trail"); // and no trail is asked for a run that has none
  });

  it("says a trail was capped", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ trail: { ...TRAIL_STATE, truncated: true } })), "/api/runs/run-1/trail": trailPage(RECORDS.slice(0, 2)) });
    open();
    expect(await screen.findByText("The trail reached its size cap")).toBeInTheDocument();
  });

  it("explains an empty trail for a run that is still going, and a finished one", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "running" })), "/api/runs/run-1/trail": trailPage([]) });
    const first = open();
    expect(await screen.findByText("No records yet")).toBeInTheDocument();
    first.unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open();
    expect(await screen.findByText("This trail has no records")).toBeInTheDocument();
  });

  it("shows the ledger's stages under an empty trail, but not under a filter that matches nothing (the filter hides them)", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    const first = open();
    await screen.findByText("This trail has no records");
    expect(within(screen.getByRole("list", { name: "Ledger stages" })).getAllByRole("listitem")).toHaveLength(3);
    first.unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open("/runs/run-1?kind=tool");
    await screen.findByText("No record matches");
    expect(screen.queryByRole("list", { name: "Ledger stages" })).toBeNull();
  });
});

describe("RunDetailPage: a run that is still going", () => {
  it("explains the 15 second granularity and polls the run and its trail every 5 seconds", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "running", duration_s: 30 })), "/api/runs/run-1/trail": trailPage(RECORDS.slice(0, 2)) });
    open();
    expect(await screen.findByText("This run is still going")).toBeInTheDocument();
    expect(screen.getByText(/refreshing by itself/)).toBeInTheDocument();
    const runs = askedFor(asked.urls, "/api/runs/run-1").length;
    const trails = askedFor(asked.urls, "/api/runs/run-1/trail").length;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(askedFor(asked.urls, "/api/runs/run-1").length).toBeGreaterThan(runs);
    expect(askedFor(asked.urls, "/api/runs/run-1/trail").length).toBeGreaterThan(trails);
  });

  it("follows a long trail to its end by itself while the run is going, and leaves a finished one to 'Load more'", async () => {
    const pages = (url: URL) =>
      url.searchParams.get("cursor") === null ? json(200, { records: RECORDS.slice(0, 2), next: "2", trail: TRAIL_STATE }) : json(200, { records: [RECORDS[3] as TrailRecord], next: null, trail: TRAIL_STATE });
    const live = fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, { outcome: "running" })), "/api/runs/run-1/trail": pages });
    const first = open();
    expect(await screen.findByText("I will read the router first.")).toBeInTheDocument(); // record 4, on page 2, with no click
    expect(askedFor(live.urls, "/api/runs/run-1/trail").map((url) => url.searchParams.get("cursor"))).toContain("2");
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
    first.unmount();
    const done = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": pages });
    open();
    await screen.findByRole("button", { name: "Load more" });
    expect(listed(done.urls).map((url) => url.searchParams.get("cursor"))).toEqual([null]);
  });

  it("does not poll a finished run", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const asked = fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage(RECORDS.slice(0, 2)) });
    open();
    await screen.findByRole("list", { name: "Trail" });
    const mine = () => asked.filter((path) => path.startsWith("/api/runs/run-1")).length;
    const before = mine();
    await vi.advanceTimersByTimeAsync(12_000);
    expect(mine()).toBe(before);
  });

  it("reads the trail once more when the run ends, for the records after the last poll", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let finished = false;
    const asked = fakeApi({
      "/api/runs/run-1": () => json(200, runDetail({}, finished ? {} : { outcome: "running" })),
      "/api/runs/run-1/trail": () => json(200, { records: finished ? RECORDS.slice(0, 3) : RECORDS.slice(0, 2), next: null, trail: TRAIL_STATE }),
    });
    open();
    const list = await screen.findByRole("list", { name: "Trail" });
    expect(screen.getByText("This run is still going")).toBeInTheDocument();
    expect(within(list).queryByText("Injected context")).toBeNull();
    finished = true;
    await vi.advanceTimersByTimeAsync(5_100);
    expect(await within(await screen.findByRole("list", { name: "Trail" })).findByText("Injected context")).toBeInTheDocument();
    expect(screen.queryByText("This run is still going")).toBeNull();
    const trails = askedFor(asked.urls, "/api/runs/run-1/trail").length;
    await vi.advanceTimersByTimeAsync(12_000);
    expect(askedFor(asked.urls, "/api/runs/run-1/trail").length).toBe(trails); // and then it stops
  });
});

describe("RunDetailPage: values an agent's account can write", () => {
  it("draws a trail whose records have a kind named like an object property, or an agent that is not text", async () => {
    const hostile = [
      trailRecord(1, { kind: "__proto__" }),
      trailRecord(2, { kind: "constructor" }),
      trailRecord(3, { kind: "tool", agent: {} as unknown as string }),
      trailRecord(4, { kind: "assistant", agent: [{}] as unknown as string, preview: "after the hostile ones" }),
      trailRecord(5, { kind: "assistant", agent: 5 as unknown as string, preview: "a number as the agent" }),
    ];
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ stages: [] })), "/api/runs/run-1/trail": trailPage(hostile) });
    open();
    expect(await screen.findByText("after the hostile ones")).toBeInTheDocument();
    expect(screen.getByText("a number as the agent")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: HEADING })).toBeInTheDocument(); // the page around it is still there
    expect(within(screen.getByRole("list", { name: "Trail" })).getAllByRole("listitem")).toHaveLength(5);
    expect(screen.queryByText(/could not be shown/i)).toBeNull();
  });

  it("names the host of the pull request link, so a forged ledger entry does not pass as a pull request on GitHub", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ change_url: "https://github.com/acme/api/pull/12" })), "/api/runs/run-1/trail": trailPage([]) });
    const first = open();
    const real = await screen.findByRole("link", { name: /#12/ });
    expect(real).toHaveTextContent("(github.com)");
    first.unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ change_url: "https://evil.example/github-login" })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    const forged = await screen.findByRole("link", { name: /#12/ });
    expect(forged).toHaveAttribute("href", "https://evil.example/github-login");
    expect(forged).toHaveTextContent("(evil.example)");
  });

  it("is headed by the title of the task, with its thread under it, and both are links to a web address only", async () => {
    const page = (run: Parameters<typeof runDetail>[1]) => {
      fakeApi({ "/api/runs/run-1": () => json(200, runDetail({}, run)), "/api/runs/run-1/trail": trailPage([]) });
      return open();
    };
    const first = page({});
    const [title, thread] = [await screen.findByRole("link", { name: HEADING }), screen.getByRole("link", { name: THREAD })];
    for (const link of [title, thread]) {
      expect(link).toHaveAttribute("href", "https://github.com/acme/api/issues/7");
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noreferrer noopener");
    }
    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading).toContainElement(title);
    expect(heading).not.toContainElement(thread);
    first.unmount();
    for (const url of ["http://github.com/acme/api/issues/7", "javascript:alert(1)", null]) {
      const view = page({ thread_url: url });
      expect(await screen.findByRole("heading", { name: HEADING })).toBeInTheDocument();
      expect(screen.getByText("acme/api#7")).toBeInTheDocument();
      expect(screen.queryByRole("link", { name: /acme\/api#7|Fix the login/ })).toBeNull();
      if (url !== null) expect(screen.queryByText(url, { exact: false })).toBeNull();
      view.unmount();
    }
    // Without a title the thread is the headline, once.
    page({ title: null });
    expect(await screen.findByRole("heading", { name: THREAD })).toContainElement(screen.getByRole("link", { name: THREAD }));
  });

  it("shows no link for an address that is not https", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ change_url: "javascript:alert(1)" })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    await screen.findByRole("heading", { name: HEADING });
    expect(screen.queryByRole("link", { name: /#12/ })).toBeNull();
    expect(screen.getByText("javascript:alert(1)")).toBeInTheDocument(); // as text
  });
});

describe("RunDetailPage: the tests badge", () => {
  const badgeOf = async (given: { status: string; validation: Array<{ command: string; code: number | null }> }) => {
    const tests = { ...given, validation: given.validation.map((entry) => ({ ...entry, ms: null })) };
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ tests })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    await screen.findByRole("heading", { name: HEADING });
    return screen.getByText(tests.status, { selector: "span" }).closest("[data-tone]");
  };

  it("does not paint a skipped gate (a repo with no test command) as a failure", async () => {
    expect(await badgeOf({ status: "skipped", validation: [] })).toHaveAttribute("data-tone", "neutral");
  });

  it("keeps passed green and failed red", async () => {
    expect(await badgeOf({ status: "failed", validation: [{ command: "npm test", code: 1 }] })).toHaveAttribute("data-tone", "error");
  });

  it("titles the tab with the run", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail()), "/api/runs/run-1/trail": trailPage([]) });
    open();
    await screen.findByRole("heading", { name: HEADING });
    expect(document.title).toBe("acme/api#7 · abox");
  });
});

describe("RunDetailPage: what a person looks at first", () => {
  const FILES = { guarded: { list: ["ci/<b>build</b>.yml"], more: 2 }, high_risk: { list: ["package.json"], more: 0 } };

  it("names the security-sensitive files and who approved them, and the high-risk ones, above the changes", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ ...FILES, approved_by: "alice" })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    const guarded = await screen.findByRole("region", { name: "Security-sensitive changes" });
    expect(guarded).toHaveTextContent("Approved by alice");
    expect(within(guarded).getByRole("list", { name: "Security-sensitive files" })).toHaveTextContent("ci/<b>build</b>.ymland 2 more");
    const risky = screen.getByRole("region", { name: "High-risk changes" });
    expect(risky).toHaveTextContent("package.json");
    const changes = screen.getByRole("region", { name: "Changes" });
    expect(guarded.compareDocumentPosition(changes) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(risky.compareDocumentPosition(changes) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("says that a held change waits, and has neither section without such files", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ guarded: FILES.guarded }, { outcome: "paused", reason: "push" })), "/api/runs/run-1/trail": trailPage([]) });
    const { unmount } = open();
    expect(await screen.findByRole("region", { name: "Security-sensitive changes" })).toHaveTextContent("Waiting for approval");
    unmount();
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ high_risk: { list: [], more: 0 } })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    await screen.findByRole("heading", { name: HEADING });
    expect(screen.queryByRole("region", { name: /Security-sensitive|High-risk/ })).not.toBeInTheDocument();
  });

  it("says which run's change an approval pushed", async () => {
    fakeApi({ "/api/runs/run-1": () => json(200, runDetail({ approves: "run-0", approved_by: "alice", sessions: [] })), "/api/runs/run-1/trail": trailPage([]) });
    open();
    expect(await screen.findByText("This run only pushed a change")).toBeInTheDocument();
    expect(screen.getByText(/It pushed the change of run/)).toHaveTextContent("It pushed the change of run run-0, which a person approved.");
    expect(screen.getByRole("link", { name: "run-0" })).toHaveAttribute("href", "/runs/run-0");
  });
});
