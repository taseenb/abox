import type { RunDetail } from "@api/types";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { memo, useCallback, useEffect, useRef, type FormEvent } from "react";

import { LoadMore } from "@/components/data-table";
import { Dimmed, Loading, LoadFailed, NoTrail, StaleNotice, TrailsDisabled } from "@/components/states";
import { StageRow, TrailRow } from "@/components/trail-rows";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { FilterBar } from "@/components/ui/controls";
import { Field, OptionSelect, SyncedInput } from "@/components/ui/fields";
import { Section, Stack, Surface } from "@/components/ui/layout";
import { List } from "@/components/ui/list";
import { api } from "@/lib/api";
import { useCursorRows } from "@/lib/cursor";
import { plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { POLL_MS } from "@/lib/live";
import { agentName, sessionName } from "@/lib/roles";
import { Link, type NavigateOptions } from "@/lib/router";
import { APPLIED_AT_ONCE } from "@/lib/url-state";
import { mergeTimeline } from "@/lib/timeline";
import { TRAIL_KINDS } from "@/lib/trail-text";

/** `n` starts the list near one record (a link from the search). */
export interface TrailFilters {
  session: string;
  kind: string;
  q: string;
  n: string;
}
export const TRAIL_FILTERS: TrailFilters = { session: "", kind: "", q: "", n: "" };

const PAGE = 100;
const CONTEXT = 5;
const MAX_CURSOR = 2 ** 31;

export function startCursor(n: string): string | undefined {
  if (!/^[1-9]\d{0,9}$/.test(n)) return undefined;
  const cursor = Math.min(Number(n), MAX_CURSOR) - 1 - CONTEXT;
  return cursor > 0 ? String(cursor) : undefined;
}

const shortId = (id: string): string => (id.length > 14 ? `${id.slice(0, 14)}…` : id);

interface TrailProps {
  runId: string;
  detail: RunDetail;
  active: boolean;
  filters: TrailFilters;
  setFilters: (patch: Partial<TrailFilters>, options?: NavigateOptions) => void;
}


/** Memoised: the run's page polls, and an unchanged trail must not redraw. */
export const RunTrail = memo(function RunTrail(props: TrailProps) {
  return props.detail.trail.available ? (
    <TrailList {...props} />
  ) : (
    <Stack gap={6}>
      <Section icon={KIND_ICONS.trail} title="Trail">
        <TrailGone trail={props.detail.trail} />
      </Section>
      <StageList detail={props.detail} />
    </Stack>
  );
});

const startOf = (detail: RunDetail): string => detail.stages[0]?.ts ?? detail.run.started;

function StageList({ detail, level = 2 }: { detail: RunDetail; level?: 2 | 3 }) {
  if (detail.stages.length === 0) return null;
  const start = startOf(detail);
  return (
    <Section icon={KIND_ICONS.run} title="Ledger stages" description="What the ledger recorded about the run, step by step." level={level}>
      <List label="Ledger stages" ordered className="overflow-hidden">
        {detail.stages.map((stage, index) => (
          <StageRow key={`stage-${index}`} stage={stage} start={start} />
        ))}
      </List>
    </Section>
  );
}

function TrailGone({ trail }: { trail: RunDetail["trail"] }) {
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });
  // whether the writer is failing only matters for a run whose trail is missing
  const health = useQuery({ queryKey: ["health"], queryFn: api.health, staleTime: 30_000, enabled: trail.reason === "missing" });
  const errors = health.data?.trails.errors ?? 0;
  return (
    <div className="space-y-3">
      <NoTrail reason={trail.reason} retentionDays={meta.data?.retention.trail_retention_days ?? null} />
      {errors > 0 ? <TrailsDisabled errors={errors} /> : null}
    </div>
  );
}

function TrailList({ runId, detail, active, filters, setFilters }: TrailProps) {
  const client = useQueryClient();
  const start = startCursor(filters.n);
  const q = filters.q.trim();
  const narrowed = filters.session !== "" || filters.kind !== "" || q !== "";
  const list = useCursorRows({
    queryKey: ["trail", runId, filters],
    fetchPage: (cursor) => api.trail(runId, { session: filters.session, kind: filters.kind, q, limit: PAGE, cursor }),
    firstCursor: start,
    items: (page) => page.records,
    // a run that is going is read every few seconds and followed to its end; a finished one is read once
    refetchInterval: active ? POLL_MS : false,
    refetchOnWindowFocus: active,
    loadAll: active,
  });

  // when a run ends, one more read: its trail is complete before the ledger says it is over
  const wasActive = useRef(active);
  useEffect(() => {
    if (wasActive.current && !active) void client.invalidateQueries({ queryKey: ["trail", runId] });
    wasActive.current = active;
  }, [active, client, runId]);

  const onSearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setFilters({ q: String(new FormData(event.currentTarget).get("q") ?? "").trim() });
  };
  const showSession = useCallback((session: string) => setFilters({ session }), [setFilters]);

  const sessions = new Map<string, string>();
  for (const session of detail.sessions) sessions.set(session.id, sessionName(session.agent, session.session));
  for (const record of list.rows) if (!sessions.has(record.session)) sessions.set(record.session, agentName(record.agent));
  if (filters.session !== "" && !sessions.has(filters.session)) sessions.set(filters.session, "session");

  const timeline = narrowed
    ? list.rows.map((record) => ({ type: "record" as const, record }))
    : mergeTimeline(detail.stages, list.rows, { fromStart: start === undefined, complete: !list.hasMore });
  const first = startOf(detail);
  const target = Number(filters.n);

  return (
    <Section
      icon={KIND_ICONS.trail}
      title="Trail"
      description={`${plural(detail.trail.records, "record")}: every prompt, step and tool call of the run's agents, in order. Secrets in the text are masked, and each text is cut to 500 characters.`}
    >
      {active ? (
        <Alert title="This run is still going">
          A step appears here after it finishes, at most about 15 seconds later, and a long tool call appears when it ends. This list refreshes by itself.
        </Alert>
      ) : null}
      {detail.trail.truncated ? (
        <Alert variant="warning" title="The trail reached its size cap">
          Later steps are not recorded here because the trail of each run is capped at 8 MiB. The ledger stages and the totals are complete.
        </Alert>
      ) : null}

      <Surface className="p-4">
        <FilterBar
          label="Filter the trail"
          onSubmit={onSearch}
          actions={
            <>
              <Button type="submit">Find</Button>
              {narrowed ? (
                <Button type="button" variant="outline" onClick={() => setFilters({ session: "", kind: "", q: "" })}>
                  Clear
                </Button>
              ) : null}
            </>
          }
        >
          <Field label="Agent's session" htmlFor="t-session">
            <OptionSelect id="t-session" anyLabel="All sessions" value={filters.session} onChange={(event) => setFilters({ session: event.target.value }, APPLIED_AT_ONCE)} options={[...sessions].map(([id, agent]) => [id, `${agent} · ${shortId(id)}`])} />
          </Field>
          <Field label="Kind" htmlFor="t-kind">
            <OptionSelect id="t-kind" anyLabel="All kinds" value={filters.kind} onChange={(event) => setFilters({ kind: event.target.value }, APPLIED_AT_ONCE)} options={TRAIL_KINDS} />
          </Field>
          <Field label="Find in this run" htmlFor="t-q">
            <SyncedInput id="t-q" name="q" type="search" value={filters.q} placeholder="a word in a prompt, a command or an output" autoComplete="off" />
          </Field>
        </FilterBar>
      </Surface>

      {start !== undefined ? (
        <p className="text-body text-muted-foreground">
          Showing the trail from record {Number(start) + 1}, near the one you followed a link to.{" "}
          <Link to={`/runs/${encodeURIComponent(runId)}`} className="underline">
            Show it from the start
          </Link>
        </p>
      ) : null}
      {narrowed ? <p className="text-label text-muted-foreground">The ledger stages are hidden while a filter or a search word is set.</p> : null}

      {list.error !== null && list.rows.length === 0 ? (
        <LoadFailed title="Could not read the trail" error={list.error} />
      ) : list.loading ? (
        <Loading>Loading the trail…</Loading>
      ) : list.rows.length === 0 ? (
        <>
          <Alert title={narrowed ? "No record matches" : active ? "No records yet" : "This trail has no records"}>
            {narrowed
              ? "Clear the filters, or search for another word. The search covers prompts, commands and outputs as the trail stored them."
              : active
                ? "The first records appear after a step finishes, within about 15 seconds."
                : "The run ended without an agent step being recorded."}
          </Alert>
          {narrowed ? null : <StageList detail={detail} level={3} />}
        </>
      ) : (
        <Dimmed when={list.stale} className="space-y-3">
          {list.error !== null ? <StaleNotice error={list.error} /> : null}
          <List label="Trail" ordered className="overflow-hidden">
            {timeline.map((item) =>
              item.type === "stage" ? (
                <StageRow key={`stage-${detail.stages.indexOf(item.stage)}`} stage={item.stage} start={first} />
              ) : (
                <TrailRow key={`n-${item.record.n}`} record={item.record} start={first} query={q} highlight={item.record.n === target} onSession={showSession} />
              ),
            )}
          </List>
          <LoadMore noun="record" count={list.rows.length} hasMore={list.hasMore} loading={list.loadingMore} onMore={list.loadMore} />
        </Dimmed>
      )}
    </Section>
  );
}
