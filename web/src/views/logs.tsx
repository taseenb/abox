import { useQuery } from "@tanstack/react-query";
import { ArrowDownToLine, Pause, Play } from "lucide-react";
import { lazy, Suspense, useLayoutEffect, useRef, useState } from "react";

import type { JournalEntry, JournalRead } from "@api/types";

import { Loading, LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { LogPane } from "@/components/ui/code";
import { TextInput } from "@/components/ui/fields";
import { Inline, Page, Stack, ViewTabs } from "@/components/ui/layout";
import { StatusDot } from "@/components/ui/status";
import { api, sessionEnded } from "@/lib/api";
import { cn } from "@/lib/cn";
import { formatInt, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { streamPath, useEventStream, type StreamEnd } from "@/lib/stream";
import type { Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";
import { useUrlState } from "@/lib/url-state";

const LogFiles = lazy(() => import("./logs-files").then((m) => ({ default: m.LogFiles })));
const TABS = { tab: "journal" };
const VIEWS = [
  { id: "journal", label: "Journal" },
  { id: "files", label: "Files" },
] as const;
/** A pane of lines fills the window below the page's header and toolbar (at least 16 rem). */

/**
 * The journal is read once and frozen. Play follows it live from right after the last line shown; pause closes the
 * stream and buffers nothing; a pause longer than the 2000 lines the helper hands on is said as a gap.
 */

export const KEEP_LINES = 2000;
const SNAPSHOT_LINES = 100;
const UNITS = [
  { id: "agentd", label: "agentd" },
  { id: "harness", label: "harness" },
  { id: "web", label: "web" },
  { id: "secrets-proxy", label: "secrets proxy" },
  { id: "helper", label: "admin helper" },
] as const;
type Unit = (typeof UNITS)[number]["id"];
const ALL: Unit[] = UNITS.map((unit) => unit.id);
// what the helper reads when it is sent no units (journal.Default)
const DEFAULT: Unit[] = ["agentd", "harness", "web"];
const ENDED = "The stream ended. Press play to resume.";
const NAMES = ["entry", "gap"] as const;

type Line = { key: number; entry: JournalEntry } | { key: number; gap: true };

interface Shown {
  from: JournalRead;
  lines: Line[];
  cursor: string;
  next: number;
}

const unitArgs = (units: Unit[]): { units?: Unit[] } =>
  units.length === DEFAULT.length && DEFAULT.every((unit) => units.includes(unit)) ? {} : { units };

function clock(time: string): string {
  const at = Date.parse(time.replace(/(\.\d{3})\d+/, "$1"));
  return Number.isNaN(at) ? "—" : new Date(at).toLocaleTimeString(undefined, { hour12: false });
}

const tone = (priority: number): string => (priority <= 3 ? "text-destructive" : priority === 4 ? "text-warning" : "text-foreground");

/** A line: its time, its unit (7.5 rem from sm), its process (12 rem, from sm), its message. */
function LogLine({ entry }: { entry: JournalEntry }) {
  return (
    <li className="flex gap-x-3 px-3">
      <time dateTime={entry.time} title={entry.time} className="shrink-0 text-muted-foreground tabular-nums">
        {clock(entry.time)}
      </time>
      <span className="max-w-24 shrink-0 truncate text-muted-foreground sm:w-30 sm:max-w-none">{entry.unit || "—"}</span>
      <span className="w-48 shrink-0 truncate text-muted-foreground max-sm:hidden">
        {entry.ident || "—"}
        {entry.pid > 0 ? `[${entry.pid}]` : ""}
      </span>
      <span className={cn("min-w-0 flex-1 break-words whitespace-pre-wrap", tone(entry.priority))}>{entry.message}</span>
    </li>
  );
}

export function LogsPage() {
  useTitle("Logs");
  const [state, setState] = useUrlState(TABS);
  const files = state.tab === "files";
  return (
    <Page
      icon={KIND_ICONS.logs}
      title="Logs"
      description="The journal of the box's services and the box's log files. The services are agentd, the harness, the web server, the secrets proxy and the admin helper. Anything that looks like a secret is masked."
    >
      <Stack gap={4}>
        <ViewTabs label="Which logs" tabs={VIEWS} current={files ? "files" : "journal"} onSelect={(tab) => setState({ tab })} />
        {files ? (
          <Suspense fallback={<Loading />}>
            <LogFiles />
          </Suspense>
        ) : (
          <Journal />
        )}
      </Stack>
    </Page>
  );
}

function Journal() {
  const [units, setUnits] = useState<Unit[]>(DEFAULT);
  const [reads, setReads] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [from, setFrom] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  const [shown, setShown] = useState<Shown | null>(null);
  const [atBottom, setAtBottom] = useState(true);
  const box = useRef<HTMLDivElement>(null);

  const query = useQuery({
    queryKey: ["journal.read", units.join(","), reads],
    queryFn: () => api.op<JournalRead>("journal.read", { ...unitArgs(units), lines: SNAPSHOT_LINES }),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  // a snapshot just read replaces the lines, and a playing stream starts again right after it
  if (query.data !== undefined && shown?.from !== query.data) {
    setShown({ from: query.data, lines: query.data.entries.map((entry, key) => ({ key, entry })), cursor: query.data.cursor, next: query.data.entries.length });
    if (playing) setFrom(query.data.cursor);
  }
  const ready = query.data !== undefined && shown?.from === query.data;

  const stop = (said: string | null): void => {
    setPlaying(false);
    setFrom(null);
    setNotice(said);
  };
  const onEnd = (end: StreamEnd): void => {
    if (end.kind === "bad-cursor") {
      setFrom(null);
      setReads((n) => n + 1);
    } else if (end.kind === "session") {
      stop(null);
      sessionEnded();
    } else if (end.kind === "done" || end.kind === "closed") stop(ENDED);
    else stop(end.detail || end.kind);
  };
  const onEvent = (name: string, data: unknown): void =>
    setShown((s) => {
      if (s === null) return s;
      const entry = name === "entry" ? (data as JournalEntry) : null;
      const line: Line = entry !== null ? { key: s.next, entry } : { key: s.next, gap: true };
      const lines = [...s.lines, line];
      return { ...s, lines: lines.length > KEEP_LINES ? lines.slice(-KEEP_LINES) : lines, cursor: entry?.cursor || s.cursor, next: s.next + 1 };
    });
  const url = playing && ready && from !== null ? streamPath("journal.follow", { ...unitArgs(units), ...(from !== "" ? { after: from } : {}) }) : null;
  const state = useEventStream(url, NAMES, { onEvent, onEnd });

  useLayoutEffect(() => {
    if (atBottom && box.current !== null) box.current.scrollTop = box.current.scrollHeight;
  }, [shown?.lines, atBottom]);

  const play = (): void => {
    setNotice(null);
    setPlaying(true);
    setFrom(shown?.cursor ?? null);
  };
  const toggleUnit = (unit: Unit): void => {
    setFrom(null);
    setUnits((now) => (now.includes(unit) ? now.filter((u) => u !== unit) : ALL.filter((u) => u === unit || now.includes(u))));
  };
  const jump = (): void => {
    if (box.current !== null) box.current.scrollTop = box.current.scrollHeight;
    setAtBottom(true);
  };

  const status = !playing ? "Paused" : state === "open" ? "Live" : state === "reconnecting" ? "Reconnecting…" : "Connecting…";
  const statusTone: Tone = !playing ? "neutral" : state === "open" ? "running" : "info";
  const needle = filter.trim().toLowerCase();
  const all = shown?.lines ?? [];
  const visible = needle === "" ? all : all.filter((line) => !("entry" in line) || `${line.entry.unit} ${line.entry.ident} ${line.entry.message}`.toLowerCase().includes(needle));
  const count = (lines: Line[]): number => lines.filter((line) => "entry" in line).length;
  const total = count(all);

  return (
    <Stack gap={4}>
      <Inline gap={3}>
        <div role="group" aria-label="Units" className="flex flex-wrap gap-1">
          {UNITS.map((unit) => {
            const on = units.includes(unit.id);
            return (
              <Button
                key={unit.id}
                size="sm"
                variant={on ? "pressed" : "toggle"}
                aria-pressed={on}
                disabled={on && units.length === 1}
                onClick={() => toggleUnit(unit.id)}
              >
                {unit.label}
              </Button>
            );
          })}
        </div>
        <label className="flex items-center gap-2 text-meta text-muted-foreground">
          Filter
          <TextInput type="search" value={filter} onChange={(event) => setFilter(event.target.value)} className="h-8 w-56" />
        </label>
        <span className="text-label text-muted-foreground tabular-nums">{needle === "" ? plural(total, "line") : `${formatInt(count(visible))} of ${plural(total, "line")}`}</span>
        <div className="ml-auto flex items-center gap-3">
          <span aria-live="polite">
            <StatusDot tone={statusTone}>{status}</StatusDot>
          </span>
          {playing ? (
            <Button variant="outline" onClick={() => stop(null)}>
              <Pause aria-hidden="true" /> Pause
            </Button>
          ) : (
            <Button onClick={play} disabled={!ready}>
              <Play aria-hidden="true" /> Play
            </Button>
          )}
        </div>
      </Inline>

      {notice !== null ? <Alert variant="warning">{notice}</Alert> : null}

      {query.isError ? (
        <LoadFailed title="Could not read the journal" error={query.error} />
      ) : !ready ? (
        <Loading>Reading the journal…</Loading>
      ) : (
        <div className="relative">
          <LogPane
            aria-label="The journal"
            ref={box}
            onScroll={(event) => {
              const el = event.currentTarget;
              setAtBottom(el.scrollTop + el.clientHeight >= el.scrollHeight - 8);
            }}
          >
            <ol aria-label="The journal's lines" className="space-y-1">
              {visible.map((line) =>
                "entry" in line ? (
                  <LogLine key={line.key} entry={line.entry} />
                ) : (
                  <li key={line.key} className="mx-3 my-1 border-y border-dashed py-1 text-center text-muted-foreground">
                    Lines were skipped. More lines were written during the pause than the {KEEP_LINES} that are kept.
                  </li>
                ),
              )}
            </ol>
            {visible.length === 0 ? <p className="px-3 py-2 text-muted-foreground">{total === 0 ? "No lines yet." : "No lines match the filter."}</p> : null}
          </LogPane>
          {!atBottom ? (
            <Button size="sm" variant="outline" className="absolute right-4 bottom-3" onClick={jump}>
              <ArrowDownToLine aria-hidden="true" /> Jump to newest
            </Button>
          ) : null}
        </div>
      )}
    </Stack>
  );
}
