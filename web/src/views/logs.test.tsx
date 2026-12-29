import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { JournalEntry, JournalRead, OpLogList, OpLogRead } from "@api/types";
import READ from "@golden/ops/journal-read.json";
import LOGS_LIST from "@golden/ops/logs-list.json";
import LOGS_READ from "@golden/ops/logs-read.json";

import { onUnauthorized } from "@/lib/api";
import { done, opsBox, refused } from "@/test-ops";
import { renderView } from "@/test-render";
import { fakeStreams, type FakeStream } from "@/test-stream";

import { KEEP_LINES, LogsPage } from "./logs";

/** The journal: the last 100 lines, frozen; play follows, pause closes the stream, play catches up; a gap is said;
 * 2000 lines kept. */

const SNAPSHOT = READ as JournalRead;
const LAST = SNAPSHOT.cursor;

const entry = (n: number, over: Partial<JournalEntry> = {}): JournalEntry => ({
  cursor: `s=0a1b2c3d4e5f;i=${(100 + n).toString(16)}`,
  time: `2026-11-18T10:01:${String(n % 60).padStart(2, "0")}.000000Z`,
  unit: "agentd",
  ident: "agentd-wrapper",
  pid: 812,
  priority: 6,
  message: `streamed line ${n}`,
  ...over,
});

const lines = () => within(screen.getByRole("list", { name: "The journal's lines" })).queryAllByRole("listitem");
const play = () => fireEvent.click(screen.getByRole("button", { name: "Play" }));
const pause = () => fireEvent.click(screen.getByRole("button", { name: "Pause" }));

async function openLogs(answer: (body: Record<string, unknown>) => Response = () => done(SNAPSHOT)) {
  const streams = fakeStreams();
  const box = opsBox({ "journal.read": answer }, ["journal.read"]);
  const view = renderView(<LogsPage />, "/logs");
  await screen.findByText(SNAPSHOT.entries[0]!.message);
  return { streams, box, view };
}

const latest = (streams: FakeStream[]): FakeStream => streams.at(-1) as FakeStream;

describe("the Logs page", () => {
  it("reads the last 100 lines of the three units once, shows them frozen and paused, with their tones", async () => {
    const { streams, box } = await openLogs();
    expect(screen.getByRole("heading", { name: "Logs" })).toBeInTheDocument();
    expect(box.sent).toEqual([expect.objectContaining({ name: "journal.read", body: { lines: 100 } })]);
    expect(lines()).toHaveLength(4);
    const [first, , error, pid1] = lines();
    expect(first).toHaveTextContent("agentd");
    expect(first).toHaveTextContent("agentd-wrapper[812]");
    expect(first).toHaveTextContent("poll: 3 repositories, 0 new mentions");
    const time = first!.querySelector("time") as HTMLElement;
    expect(time).toHaveAttribute("dateTime", SNAPSHOT.entries[0]!.time);
    expect(time).toHaveAttribute("title", SNAPSHOT.entries[0]!.time);
    expect(within(error!).getByText(/admin helper cannot be reached/)).toHaveClass("text-destructive");
    expect(within(lines()[1]!).getByText(/429/)).toHaveClass("text-warning");
    expect(pid1).toHaveTextContent("systemd[1]");
    expect(screen.getByText("Paused")).toBeInTheDocument();
    expect(screen.getByText("4 lines")).toBeInTheDocument();
    expect(streams).toHaveLength(0);
  });

  it("play follows after the last line shown; pause closes it and keeps the lines; play again catches up from there", async () => {
    const { streams } = await openLogs();
    play();
    expect(streams).toHaveLength(1);
    expect(streams[0]!.url.startsWith("/api/stream/journal.follow?")).toBe(true);
    expect(streams[0]!.args()).toEqual({ after: LAST });
    expect(screen.getByText("Connecting…")).toBeInTheDocument();
    streams[0]!.open();
    expect(screen.getByText("Live")).toBeInTheDocument();
    streams[0]!.send("entry", entry(1));
    streams[0]!.send("entry", entry(2));
    expect(lines()).toHaveLength(6);
    expect(lines()[5]).toHaveTextContent("streamed line 2");
    pause();
    expect(streams[0]!.closed).toBe(true);
    expect(screen.getByText("Paused")).toBeInTheDocument();
    expect(lines()).toHaveLength(6);
    play();
    expect(streams).toHaveLength(2);
    expect(streams[1]!.args()).toEqual({ after: entry(2).cursor });
  });

  it("a gap is a divider that says why", async () => {
    const { streams } = await openLogs();
    play();
    streams[0]!.open();
    streams[0]!.send("gap", true);
    streams[0]!.send("entry", entry(1));
    const gap = lines()[4] as HTMLElement;
    expect(gap).toHaveTextContent("Lines were skipped. More lines were written during the pause than the 2000 that are kept.");
    expect(lines()[5]).toHaveTextContent("streamed line 1");
  });

  it("a gap past the lines kept stays at the top of a full view", async () => {
    const { streams } = await openLogs();
    play();
    streams[0]!.open();
    streams[0]!.sendAll("entry", Array.from({ length: KEEP_LINES }, (_, i) => entry(i)));
    streams[0]!.send("gap", true);
    streams[0]!.sendAll("entry", Array.from({ length: KEEP_LINES - 1 }, (_, i) => entry(5000 + i)));
    expect(lines()).toHaveLength(KEEP_LINES);
    expect(lines()[0]).toHaveTextContent("Lines were skipped");
    expect(lines()[1]).toHaveTextContent("streamed line 5000");
  });

  it("a unit switched off reads the snapshot again for the others, and a playing stream starts again from it", async () => {
    const { streams, box } = await openLogs((body) =>
      done(Array.isArray(body.units) ? { entries: [SNAPSHOT.entries[0]!], cursor: SNAPSHOT.entries[0]!.cursor } : SNAPSHOT),
    );
    play();
    streams[0]!.open();
    fireEvent.click(screen.getByRole("button", { name: "web" }));
    expect(screen.getByRole("button", { name: "web" })).toHaveAttribute("aria-pressed", "false");
    await waitFor(() => expect(lines()).toHaveLength(1));
    expect(box.sent.at(-1)?.body).toEqual({ units: ["agentd", "harness"], lines: 100 });
    expect(streams[0]!.closed).toBe(true);
    await waitFor(() => expect(streams).toHaveLength(2));
    expect(streams[1]!.args()).toEqual({ units: ["agentd", "harness"], after: SNAPSHOT.entries[0]!.cursor });
  });

  it("lists five units, the default three on: the secrets proxy and the admin helper are asked for by name, the three never", async () => {
    const { box } = await openLogs();
    const group = screen.getByRole("group", { name: "Units" });
    const toggles = within(group).getAllByRole("button");
    expect(toggles.map((button) => button.textContent)).toEqual(["agentd", "harness", "web", "secrets proxy", "admin helper"]);
    expect(toggles.map((button) => button.getAttribute("aria-pressed"))).toEqual(["true", "true", "true", "false", "false"]);
    fireEvent.click(screen.getByRole("button", { name: "admin helper" }));
    await waitFor(() => expect(box.sent.at(-1)?.body).toEqual({ units: ["agentd", "harness", "web", "helper"], lines: 100 }));
    fireEvent.click(screen.getByRole("button", { name: "secrets proxy" }));
    await waitFor(() => expect(box.sent.at(-1)?.body).toEqual({ units: ["agentd", "harness", "web", "secrets-proxy", "helper"], lines: 100 }));
    fireEvent.click(screen.getByRole("button", { name: "admin helper" }));
    fireEvent.click(screen.getByRole("button", { name: "secrets proxy" }));
    await waitFor(() => expect(box.sent.at(-1)?.body).toEqual({ lines: 100 }));
  });

  it("the filter narrows the lines shown, and the count says so", async () => {
    await openLogs();
    fireEvent.change(screen.getByLabelText("Filter"), { target: { value: "429" } });
    expect(lines()).toHaveLength(1);
    expect(lines()[0]).toHaveTextContent("provider answered 429");
    expect(screen.getByText("1 of 4 lines")).toBeInTheDocument();
  });

  it("keeps the newest 2000 lines", async () => {
    const { streams } = await openLogs();
    play();
    streams[0]!.open();
    streams[0]!.sendAll(
      "entry",
      Array.from({ length: KEEP_LINES + 100 }, (_, i) => entry(i)),
    );
    expect(KEEP_LINES).toBe(2000);
    expect(lines()).toHaveLength(2000);
    expect(lines()[0]).toHaveTextContent("streamed line 100"); // the four snapshot lines and the first 100 streamed are dropped
    expect(lines().at(-1)).toHaveTextContent(`streamed line ${KEEP_LINES + 99}`);
    expect(screen.getByText("2,000 lines")).toBeInTheDocument();
  });

  it("follows the newest while at the bottom; scrolled up, it holds the view and offers to jump", async () => {
    const { streams } = await openLogs();
    const box = screen.getByRole("list", { name: "The journal's lines" }).parentElement as HTMLElement;
    const metrics = { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 };
    for (const name of ["scrollHeight", "clientHeight"] as const) Object.defineProperty(box, name, { configurable: true, get: () => metrics[name] });
    Object.defineProperty(box, "scrollTop", { configurable: true, get: () => metrics.scrollTop, set: (value: number) => void (metrics.scrollTop = value) });
    play();
    streams[0]!.open();
    metrics.scrollHeight = 1100;
    streams[0]!.send("entry", entry(1));
    expect(metrics.scrollTop).toBe(1100);
    expect(screen.queryByRole("button", { name: "Jump to newest" })).toBeNull();

    metrics.scrollTop = 200;
    fireEvent.scroll(box);
    metrics.scrollHeight = 1200;
    streams[0]!.send("entry", entry(2));
    expect(metrics.scrollTop).toBe(200);
    fireEvent.click(screen.getByRole("button", { name: "Jump to newest" }));
    expect(metrics.scrollTop).toBe(1200);
    expect(screen.queryByRole("button", { name: "Jump to newest" })).toBeNull();
  });

  it("leaving the page closes the stream", async () => {
    const { streams, view } = await openLogs();
    play();
    view.unmount();
    expect(streams[0]!.closed).toBe(true);
  });

  it("says why a stream stopped: busy, ended, its line lost; reconnecting; a bad cursor reads again; the session's end", async () => {
    let reads = 0;
    const { streams } = await openLogs(() => {
      reads += 1;
      return done(SNAPSHOT);
    });
    play();
    latest(streams).send("error", { kind: "busy", detail: "too many live streams: close one on another page and press play again" });
    expect(screen.getByText(/too many live streams/)).toBeInTheDocument();
    expect(screen.getByText("Paused")).toBeInTheDocument();

    play();
    expect(screen.queryByText(/too many live streams/)).toBeNull();
    latest(streams).open();
    latest(streams).send("end", { reason: "timeout" });
    expect(screen.getByText("Reconnecting…")).toBeInTheDocument();
    latest(streams).open();
    latest(streams).send("end", { reason: "done" });
    expect(screen.getByText("The stream ended. Press play to resume.")).toBeInTheDocument();

    play();
    latest(streams).drop(true);
    expect(screen.getByText("The stream ended. Press play to resume.")).toBeInTheDocument();

    play();
    const count = streams.length;
    latest(streams).send("error", { kind: "bad-cursor", detail: "the journal cannot start after that cursor. Read its last lines again" });
    await waitFor(() => expect(reads).toBe(2));
    await waitFor(() => expect(streams.length).toBe(count + 1));
    expect(latest(streams).args()).toEqual({ after: LAST });

    let lost = 0;
    const stop = onUnauthorized(() => (lost += 1));
    latest(streams).send("error", { kind: "session", detail: "the session has ended: log in again" });
    stop();
    expect(lost).toBe(1);
    expect(screen.getByText("Paused")).toBeInTheDocument();
  });

  it("a snapshot the box cannot read is said in its words", async () => {
    fakeStreams();
    opsBox({ "journal.read": () => refused(502, "journalctl failed: exit 1", "failed") }, ["journal.read"]);
    renderView(<LogsPage />, "/logs");
    expect(await screen.findByText(/journalctl failed: exit 1/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Play" })).toBeDisabled();
  });
});

const FILES = LOGS_LIST as OpLogList;
const FILE = LOGS_READ as OpLogRead;

describe("the Logs page's files", () => {
  const files = () => within(screen.getByRole("list", { name: "The log files" })).getAllByRole("listitem");
  const fileLines = () => within(screen.getByRole("list", { name: "The file's lines" })).getAllByRole("listitem");

  it("keeps the journal first; Files is a tab whose choice goes to the URL", async () => {
    const box = opsBox({ "journal.read": () => done(SNAPSHOT), "logs.list": () => done(FILES) }, ["journal.read", "logs.list"]);
    renderView(<LogsPage />, "/logs");
    await screen.findByText(SNAPSHOT.entries[0]!.message);
    expect(screen.getByRole("tab", { name: "Journal" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    await screen.findByRole("list", { name: "The log files" });
    expect(window.location.search).toBe("?tab=files");
    expect(screen.queryByRole("list", { name: "The journal's lines" })).not.toBeInTheDocument();
    expect(box.sent.map((op) => op.name)).toEqual(["journal.read", "logs.list"]);
  });

  it("lists the folder newest first with each file's kind, and shows a file's last lines, masked, wrapped or not", async () => {
    const box = opsBox({ "logs.list": () => done(FILES), "logs.read": () => done(FILE) }, ["logs.list", "logs.read"]);
    renderView(<LogsPage />, "/logs?tab=files");
    await screen.findByRole("list", { name: "The log files" });
    expect(files().map((item) => within(item).getByText(/\.(log|jsonl|txt)$/).textContent)).toEqual(FILES.files.map((f) => f.name));
    expect(within(files()[0]!).getByText("doctor")).toBeInTheDocument();
    expect(within(files()[0]!).getByText("latest")).toBeInTheDocument();
    expect(within(files()[1]!).getByText("audit trail")).toBeInTheDocument();
    expect(within(files()[3]!).queryByText("latest")).not.toBeInTheDocument();
    expect(screen.getByText(/The newest 5 of 350 files in/)).toBeInTheDocument();
    expect(screen.getByText("Pick a file to read its last lines.")).toBeInTheDocument();

    fireEvent.click(within(files()[2]!).getByRole("button"));
    await screen.findByRole("list", { name: "The file's lines" });
    expect(fileLines()).toHaveLength(4);
    expect(fileLines()[1]).toHaveTextContent("abox: the token in force: ghp_[MASKED]");
    expect(screen.getByText(/the last 4 lines only/)).toBeInTheDocument();
    expect(box.sent.at(-1)).toEqual(expect.objectContaining({ name: "logs.read", body: { name: FILE.name, lines: 500 } }));
    expect(fileLines()[0]).toHaveClass("whitespace-pre-wrap");
    fireEvent.click(screen.getByRole("button", { name: "Wrap" }));
    expect(screen.getByRole("button", { name: "Wrap" })).toHaveAttribute("aria-pressed", "false");
    expect(fileLines()[0]).toHaveClass("whitespace-pre");

    fireEvent.change(screen.getByLabelText("Lines"), { target: { value: "2000" } });
    await waitFor(() => expect(box.sent.at(-1)).toEqual(expect.objectContaining({ name: "logs.read", body: { name: FILE.name, lines: 2000 } })));
    const before = box.count("logs.list");
    await waitFor(() => expect(screen.getByRole("button", { name: "Refresh" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(box.count("logs.list")).toBe(before + 1));
  });

  it("says the box's refusal of a file, and an empty folder", async () => {
    opsBox({ "logs.list": () => done(FILES), "logs.read": () => refused(422, "no such file among the box's newest 200 log files. logs.list lists them") }, ["logs.list", "logs.read"]);
    const first = renderView(<LogsPage />, "/logs?tab=files");
    await screen.findByRole("list", { name: "The log files" });
    fireEvent.click(within(files()[0]!).getByRole("button"));
    expect(await screen.findByText(/no such file among the box's newest 200 log files/)).toBeInTheDocument();
    first.unmount();
    opsBox({ "logs.list": () => done({ dir: "/var/log/abox", files: [], total: 0 }) }, ["logs.list"]);
    renderView(<LogsPage />, "/logs?tab=files");
    expect(await screen.findByText(/There is no log file in/)).toBeInTheDocument();
  });
});
