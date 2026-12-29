import { useState } from "react";

import { AgentSquare } from "@/components/look/marks";
import { Wave } from "@/components/look/wave";
import { useLive, useNow } from "@/lib/live";
import { ApiFailure } from "@/lib/api";
import { relativeTime } from "@/lib/format";
import { Link } from "@/lib/router";
import { TIMELINE_ROLES } from "@/lib/run-timeline";
import { cn } from "@/lib/cn";

/** The answers the status's line keeps: the runs in flight at each of the last 16. */
const SERIES = 16;

/** Next to a stalled tunnel, "updated 9 sec. ago" turns into "not reachable" instead of a frozen number. */
export function LiveStatus() {
  const live = useLive();
  const now = useNow(1000);
  const unreachable = live.isError && live.error instanceof ApiFailure && live.error.kind === "unreachable";
  const all = live.data?.runs ?? [];
  // a waiting run holds no slot and no session: named apart, never counted as work
  const runs = all.filter((run) => run.phase !== "waiting");
  const waiting = all.length - runs.length;
  // the line is a measurement, not a decoration (motion means state): the runs in flight at each answer, as steps. A
  // new answer (its dataUpdatedAt) adds its step while rendering, React's way to adjust state when a prop changes
  const [line, setLine] = useState<{ at: number; series: readonly number[] }>({ at: 0, series: [] });
  if (live.dataUpdatedAt > 0 && live.dataUpdatedAt !== line.at) setLine({ at: live.dataUpdatedAt, series: [...line.series, runs.length].slice(-SERIES) });
  const active = runs.length === 1 ? (runs[0] ?? null) : null;
  // the agent at work, as the lane shows it: the farthest one, because the lead is active while its builder works
  const role = active === null ? undefined : TIMELINE_ROLES.findLast((one) => active.agents.some(({ agent, state }) => agent === one && state === "active"));
  const working = active !== null
    ? `Working on ${active.thread}${active.phase !== null ? ` · ${active.phase}` : ""}`
    : runs.length > 1
      ? `Working on ${runs.length} runs: ${runs.map((run) => run.thread).join(", ")}`
      : waiting > 0
        ? "Waiting"
        : "Idle";
  const said = unreachable
    ? "Not reachable"
    : live.data === undefined
      ? "Connecting…"
      : waiting > 0 && working !== "Waiting"
        ? `${working} · ${waiting} waiting`
        : waiting > 0
          ? `${waiting} waiting to start`
          : working;
  // the units the runs use restart once the runs in flight are done (new runs wait for them), and a reload agentd
  // refused keeps the values it had: both said after the work, as `abox status` says them
  const owed = live.data?.restart_owed;
  const notes = [
    owed !== undefined ? `restart owed${owed.length > 0 ? `: ${owed.join(", ")}` : ""} (${runs.length} ${runs.length === 1 ? "run" : "runs"} running)` : null,
    live.data?.reload_refused !== undefined ? `agentd: ${live.data.reload_refused}` : null,
  ].filter((note): note is string => note !== null);
  const text = !unreachable && notes.length > 0 ? [said, ...notes].join(" · ") : said;
  const label = (
    <span className="flex min-w-0 items-center gap-2">
      {unreachable ? (
        <span aria-hidden="true" className="size-2.5 shrink-0 rounded-xs bg-destructive" />
      ) : role !== undefined ? (
        <AgentSquare role={role} active />
      ) : runs.length > 0 ? (
        <span aria-hidden="true" className="size-2.5 shrink-0 rounded-xs bg-foreground" />
      ) : (
        <span aria-hidden="true" className="size-2.5 shrink-0 rounded-xs border border-edge" />
      )}
      <span className="truncate max-sm:sr-only">{text}</span>
    </span>
  );
  return (
    <div
      title={text}
      className={cn("flex h-8 min-w-0 items-center gap-3 rounded-lg border bg-card pr-3 pl-2 text-meta shadow-xs max-sm:w-8 max-sm:justify-center max-sm:px-0", runs.length > 0 && !unreachable && "border-edge/60")}
    >
      {/* only the words are a live region: the age changes every second and must not be read out each time */}
      <div role="status" className="min-w-0">
        {active !== null && !unreachable ? (
          <Link to={`/runs/${encodeURIComponent(active.run_id)}`} className="min-w-0 rounded-sm hover:text-foreground hover:underline">
            {label}
          </Link>
        ) : (
          label
        )}
      </div>
      {/* the runs in flight over the last answers; the last point breathes while the box answers */}
      <Wave values={line.series.length > 0 ? line.series : [0]} width={64} height={16} live={!unreachable && live.data !== undefined} className="max-sm:hidden" />
      {live.dataUpdatedAt > 0 ? (
        <span className="hidden shrink-0 text-label text-muted-foreground tabular-nums xl:inline">
          {unreachable ? "last answer " : "updated "}
          {relativeTime(live.dataUpdatedAt, now)}
        </span>
      ) : null}
    </div>
  );
}
