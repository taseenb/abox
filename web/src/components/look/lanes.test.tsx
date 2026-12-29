import type { TrailRecord } from "@api/types";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { liveRun, runDetail, trailRecord } from "@/test-data";
import { fakeApi, IDLE, json } from "@/test-server";
import { renderView } from "@/test-render";

import type { Figure, RecordShown } from "./atlas";
import { Dormant, Lane, Lanes } from "./lanes";

const play = vi.hoisted(() => vi.fn());
vi.mock("./atlas", () => ({ play }));

/** The figure the player was last given. */
let shown: Figure | null = null;
const player = { set: vi.fn((next: Figure) => void (shown = next)), run: vi.fn(), seek: vi.fn(), listen: vi.fn(), destroy: vi.fn() };
const runs = () => (shown !== null && "runs" in shown.shows ? shown.shows : null);

const op = (result: unknown) => () => json(200, { id: "e".repeat(16), ok: true, result });
const box = (provides: string[] = [], more: Parameters<typeof fakeApi>[0] = {}) =>
  fakeApi({ "/api/ops/ext.list": op({ extensions: [{ id: "one", installed: "1.0.0", provides }, { id: "two", provides: ["memory@1"] }] }), ...more });

beforeEach(() => {
  shown = null;
  player.destroy.mockClear();
  play.mockReset().mockImplementation((_host: HTMLElement, first: Figure) => ((shown = first), player));
  vi.stubGlobal("IntersectionObserver", class {});
});
afterEach(() => vi.unstubAllGlobals());

describe("Lanes", () => {
  it("draws Memory only when an installed extension provides it", async () => {
    box(["trigger@1"]);
    const without = renderView(<Lanes runs={[liveRun()]} slots={2} view="above" />);
    await waitFor(() => expect(shown).not.toBeNull());
    await act(() => new Promise((done) => setTimeout(done, 20)));
    expect(shown).toMatchObject({ memory: false, angle: "above", run: null });
    without.unmount();
    expect(player.destroy).toHaveBeenCalled();
    box(["memory@1"]);
    renderView(<Lanes runs={[liveRun()]} slots={2} view="corner" />);
    await waitFor(() => expect(shown?.memory).toBe(true));
    expect(shown?.angle).toBeUndefined();
  });

  it("opens the run that is pressed", async () => {
    box();
    renderView(<Lanes runs={[liveRun()]} slots={2} view="corner" />);
    await waitFor(() => expect(shown).not.toBeNull());
    act(() => shown?.onRun?.("run-1"));
    expect(window.location.pathname).toBe("/runs/run-1");
  });

  it("draws what the live answer says of a run and of the queue, and asks for nothing else", async () => {
    const asked = box();
    const [run, queue] = [liveRun({ project: "shop", repos: ["acme/api", "acme/web"] }), [{ source: "github", thread: "acme/web#9", repo: "acme/web" }]];
    renderView(<Lanes runs={[run]} slots={2} view="corner" queue={queue} />);
    await waitFor(() => expect(runs()).toMatchObject({ runs: [run], queue }));
    expect(asked.filter((path) => /projects|runs/.test(path))).toEqual([]);
  });

  it("draws the person's sessions and the requests through the secrets proxy as the box says them", async () => {
    box();
    const [requests, sessions] = [[{ secret: "SERVICE_KEY", host: "service.example", minute: "2026-12-26T10:00:00.000Z", count: 2 }], [{ harness: "Claude", repo: "acme/web", started_at: "2026-12-26T09:00:00.000Z" }]];
    const all = renderView(<Lanes runs={[]} slots={2} view="corner" requests={requests} sessions={sessions} />);
    await waitFor(() => expect(runs()).toMatchObject({ requests, sessions }));
    all.unmount();
    renderView(<Lanes runs={[liveRun()]} slots={2} view="corner" />);
    await waitFor(() => expect(runs()?.runs).toHaveLength(1));
    expect(runs()).not.toHaveProperty("requests");
  });

  it("near a run, has its last tool calls, from the end of its trail", async () => {
    const asked: string[] = [];
    box([], {
      "/api/runs/run-1": () => json(200, runDetail({ trail: { available: true, reason: null, records: 950, bytes: 1, truncated: false } }, { title: "Rate-limit the login" })),
      "/api/live": (url) => {
        asked.push(url.search);
        return json(200, { ...IDLE, after: 955, records: [trailRecord(951, { kind: "tool" }), trailRecord(952), trailRecord(953, { kind: "files" }), trailRecord(954, { kind: "synthetic", source: "memory" }), trailRecord(955, { kind: "synthetic", source: "other" }), trailRecord(800, { kind: "files" })] });
      },
      "/api/runs/run-1/trail": (url) => json(200, { records: [trailRecord(url.searchParams.get("kind") === "tree" ? 3 : 800, { kind: url.searchParams.get("kind") ?? "" })].filter(({ kind }) => kind !== "synthetic"), next: null, trail: {} }),
    });
    const far = renderView(<Lanes runs={[liveRun()]} slots={2} view="corner" near="gone" />);
    await waitFor(() => expect(shown?.run).toBeNull());
    far.unmount();
    renderView(<Lanes runs={[liveRun()]} slots={2} view="corner" near="run-1" />);
    // its last calls, and all that the trail says of its files, each line once
    await waitFor(() => expect((runs()?.calls as TrailRecord[] | undefined)?.map(({ n }) => n)).toEqual([3, 800, 953, 954, 951]));
    expect(shown?.run).toBe("run-1");
    expect(asked).toContain("?run=run-1&after=750");
  });
});

describe("Lane", () => {
  it("shows a run in flight as the box says it, and one that ended by its record", async () => {
    box();
    const live = renderView(<Lane detail={runDetail({}, { title: "Rate-limit the login" })} live={liveRun()} />);
    await waitFor(() => expect(runs()?.runs).toHaveLength(1));
    expect(shown).toMatchObject({ run: "run-1", shows: { runs: [{ title: "Rate-limit the login", thread_url: "https://github.com/acme/api/issues/7" }] } });
    expect(screen.queryByRole("slider")).toBeNull();
    live.unmount();
    // a run that the live answer just lost has no end yet
    const ending = renderView(<Lane detail={runDetail({}, { outcome: "running" })} />);
    await waitFor(() => expect(shown?.shows).toHaveProperty("detail"));
    expect(screen.queryByRole("slider")).toBeNull();
    ending.unmount();
  });

  it("plays a run that is over from what the box still has of it, and waits for the text of its change", async () => {
    const asked: string[] = [];
    let answers: (() => void) | undefined;
    box([], {
      "/api/runs/run-1/diff": () => new Promise((done) => (answers = () => done(json(200, { run_id: "run-1", stored: true, truncated: false, reason: null, files: 1, added: 1, removed: 0, text: "diff --git a/x b/x" })))) as unknown as Response,
      "/api/runs/run-1/trail": (url) => {
        if (url.searchParams.get("kind") !== "tool") return json(200, { records: url.searchParams.get("kind") === "tree" ? [trailRecord(2, { kind: "tree" })] : [], next: null, trail: {} });
        asked.push(url.search);
        const from = Number(url.searchParams.get("cursor") ?? 0);
        return json(200, { records: [trailRecord(from + 1, { kind: "tool" }), trailRecord(400, { kind: "tool" })], next: null, trail: {} });
      },
    });
    const detail = runDetail({ trail: { available: true, reason: null, records: 5000, bytes: 1, truncated: false } });
    renderView(<Lane detail={detail} />);
    expect(screen.getByRole("button", { name: "Play" })).toBeDisabled();
    await waitFor(() => expect(answers).toBeDefined());
    expect(play).not.toHaveBeenCalled();
    act(() => answers?.());
    await waitFor(() => expect(shown?.shows).toMatchObject({ detail, diff: "diff --git a/x b/x" }));
    // six pages of a long trail, at even places of it, and each call once
    await waitFor(() => expect(((shown?.shows as RecordShown).calls as TrailRecord[] | undefined)?.map(({ n }) => n)).toEqual([1, 2, 400, 834, 1667, 2501, 3334, 4167]));
    expect(asked.map((search) => new URLSearchParams(search).get("cursor"))).toEqual([null, "833", "1666", "2500", "3333", "4166"]);
    act(() => shown?.onReplay?.({ length: 10, seconds: 60, parts: [], events: [] }));
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(player.run).toHaveBeenCalledWith(true);
  });

  it("plays a run whose trail and change are gone, or cannot be read, and says what is not there", async () => {
    box([], { "/api/runs/run-1/diff": () => json(500, { error: "no" }) });
    renderView(<Lane detail={runDetail({ trail: { available: false, reason: "retention", records: 0, bytes: 0, truncated: false } })} />);
    await waitFor(() => expect(shown?.shows).toMatchObject({ diff: "", calls: [] }));
    act(() => shown?.onReplay?.({ length: 10, seconds: 60, parts: [], events: [] }));
    expect(screen.getByRole("button", { name: "Play" })).toBeEnabled();
    expect(screen.getByText(/The trail of this run is gone/)).toBeInTheDocument();
  });
});

describe("Dormant", () => {
  it("is still, dark and without a word", async () => {
    renderView(<Dormant />);
    await waitFor(() => expect(shown).toMatchObject({ shows: { runs: [] }, motion: false, silent: true }));
  });
});
