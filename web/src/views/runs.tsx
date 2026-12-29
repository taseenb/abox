import type { LiveView, RunRow } from "@api/types";
import { SearchX } from "lucide-react";
import type { FormEvent } from "react";

import { DataTable, type Column } from "@/components/data-table";
import { OutcomeBadge } from "@/components/outcome-badge";
import { Dimmed, EmptyBox, Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Time } from "@/components/time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EmptyState, FilterBar } from "@/components/ui/controls";
import { Field, OptionSelect, SyncedInput, TextInput } from "@/components/ui/fields";
import { Page, Surface } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { useCursorRows } from "@/lib/cursor";
import { formatCount, formatDuration, formatInt, formatUsd, plural, shortChange } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { POLL_MS, useLive } from "@/lib/live";
import { OUTCOMES, runReason, shownWord } from "@/lib/outcome";
import { Link } from "@/lib/router";
import { activeFilters, NO_FILTERS, runRepos, runsQuery, RUN_FILTERS, sortOf } from "@/lib/runs-query";
import { useTitle } from "@/lib/title";
import { APPLIED_AT_ONCE, useUrlState } from "@/lib/url-state";
import { useHarnesses } from "@/lib/settings";
import { capital, harnessName, wordsIn } from "@/lib/words";

const PAGE = 50;

/** The columns, in the providers' words (`said`, the live view's: each run its source's, the headings the first's). The
 * time, outcome and number columns have fixed widths, so they line up from one page of runs to the next. `harnesses`:
 * the rows name more than one harness, so each run's is shown beside it. `active`: each run in flight's last activity,
 * by run id (the live view's). */
const columnsOf = (
  said: LiveView["words"] | undefined,
  harnesses = false,
  active: ReadonlyMap<string, string> = new Map(),
  names: ReadonlyMap<string, string> = new Map(),
): Array<Column<RunRow>> => [
  { id: "started", header: "Started", width: "8rem", sortKey: "started", cell: (run) => <Time value={run.started} className="whitespace-nowrap" /> },
  {
    id: "run",
    header: "Run",
    cell: (run) => (
      <div className="min-w-0 max-w-md">
        <div className="flex flex-wrap items-center gap-2">
          <Link to={`/runs/${encodeURIComponent(run.run_id)}`} className="font-medium hover:underline">
            {run.thread}
          </Link>
          {run.kind === "correction" ? <Badge>correction</Badge> : null}
          {harnesses && run.harness !== undefined ? <Badge title={`On the harness ${run.harness}`}>{harnessName(run.harness, names)}</Badge> : null}
          {run.project !== undefined ? (
            <Link to={`/runs?project=${encodeURIComponent(run.project)}`} aria-label={`The runs of the project ${run.project}`} className="hover:underline">
              <Badge title={`Project ${run.project}: ${runRepos(run).join(", ")}`}>{run.project}</Badge>
            </Link>
          ) : null}
          {run.retried ? (
            <StatusBadge tone="info" title={`A later run exists on this ${wordsIn(said, run.source).thread}`}>
              retried
            </StatusBadge>
          ) : null}
        </div>
        {run.title !== null ? <p className="truncate text-label text-muted-foreground" title={run.title}>{run.title}</p> : null}
      </div>
    ),
  },
  {
    id: "outcome",
    header: "Outcome",
    width: "13rem",
    cell: (run) => {
      const reason = runReason(run);
      return (
        <div className="max-w-xs space-y-1">
          <OutcomeBadge outcome={run.outcome} blockClass={run.block_class} words={wordsIn(said, run.source)} />
          {reason !== null ? <p className="truncate text-label text-muted-foreground" title={reason}>{reason}</p> : null}
          {run.outcome === "running" && active.has(run.run_id) ? (
            <p className="text-label whitespace-nowrap text-muted-foreground">
              last activity <Time value={active.get(run.run_id)} />
            </p>
          ) : null}
        </div>
      );
    },
  },
  { id: "duration", header: "Duration", align: "right", width: "7rem", sortKey: "duration", cell: (run) => <span className="whitespace-nowrap">{formatDuration(run.duration_s)}{run.outcome === "running" ? "…" : ""}</span> },
  { id: "cost", header: "Cost", align: "right", width: "6rem", sortKey: "cost", cell: (run) => formatUsd(run.cost_usd) },
  {
    id: "tokens",
    header: "Tokens",
    align: "right",
    width: "6rem",
    cell: (run) =>
      run.tokens === null ? (
        "—"
      ) : (
        <span title={`${formatInt(run.tokens.input)} in, ${formatInt(run.tokens.output)} out`}>{formatCount(run.tokens.input + run.tokens.output)}</span>
      ),
  },
  { id: "pr", header: capital(wordsIn(said).short), align: "right", width: "6rem", cell: (run) => (run.change === null ? "—" : shortChange(run.change, run.repo)) },
];

export function RunsPage() {
  useTitle("Runs");
  const [filters, setFilters] = useUrlState(RUN_FILTERS);
  const live = useLive().data;
  const said = live?.words;
  const active = new Map((live?.runs ?? []).flatMap((run) => (run.last_activity_at === null ? [] : [[run.run_id, run.last_activity_at] as const])));
  const query = runsQuery(filters);
  const sort = sortOf(filters);
  const list = useCursorRows({
    queryKey: ["runs", query],
    fetchPage: (cursor) => api.runs({ ...query, limit: PAGE, cursor }),
    items: (page) => page.runs,
    refetchInterval: POLL_MS,
  });
  const filterCount = activeFilters(filters);
  const filtered = filterCount > 0;
  const repos = [...new Set(list.rows.flatMap((run) => runRepos(run)))].sort();
  const projects = [...new Set(list.rows.flatMap((run) => (run.project === undefined ? [] : [run.project])))].sort();
  const harnesses = new Set(list.rows.flatMap((run) => (run.harness === undefined ? [] : [run.harness]))).size > 1;
  const installed = useHarnesses(harnesses).data?.harnesses;
  const names = new Map((installed ?? []).map((h) => [h.id, h.name] as const));

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    const value = (name: string) => String(data.get(name) ?? "").trim();
    setFilters({ repo: value("repo"), project: value("project"), thread: value("thread"), q: value("q") });
  };

  return (
    <Page icon={KIND_ICONS.runs} title="Runs" description="Every run that the box recorded, newest first. Each row shows what the run was asked to do, how it ended and what it cost.">
      <Surface className="p-4">
        <FilterBar
          label="Filter runs"
          onSubmit={onSubmit}
          actions={
            <>
              <Button type="submit">Apply</Button>
              {filtered ? (
                <Button type="button" variant="outline" onClick={() => setFilters(NO_FILTERS)}>
                  Clear filters
                </Button>
              ) : null}
              <p className="self-center text-label whitespace-nowrap text-muted-foreground">{filtered ? `${plural(filterCount, "filter")} set` : "No filters"}</p>
            </>
          }
        >
          <Field label="Repository" htmlFor="f-repo">
            <SyncedInput id="f-repo" name="repo" value={filters.repo} list="f-repos" placeholder="OWNER/REPO" autoComplete="off" />
            <datalist id="f-repos">
              {repos.map((repo) => (
                <option key={repo} value={repo} />
              ))}
            </datalist>
          </Field>
          <Field label="Project" htmlFor="f-project">
            <SyncedInput id="f-project" name="project" value={filters.project} list="f-projects" placeholder="NAME" autoComplete="off" />
            <datalist id="f-projects">
              {projects.map((project) => (
                <option key={project} value={project} />
              ))}
            </datalist>
          </Field>
          <Field label="Thread" htmlFor="f-thread">
            <SyncedInput id="f-thread" name="thread" value={filters.thread} placeholder="OWNER/REPO#N" autoComplete="off" />
          </Field>
          <Field label="Outcome" htmlFor="f-outcome">
            <OptionSelect id="f-outcome" anyLabel="Any outcome" value={filters.outcome} onChange={(event) => setFilters({ outcome: event.target.value }, APPLIED_AT_ONCE)} options={OUTCOMES.map((outcome) => [outcome, shownWord(outcome, wordsIn(said))])} />
          </Field>
          <Field label="Kind" htmlFor="f-kind">
            <OptionSelect
              id="f-kind"
              anyLabel="Runs and corrections"
              value={filters.kind}
              onChange={(event) => setFilters({ kind: event.target.value }, APPLIED_AT_ONCE)}
              options={[
                ["run", "Runs"],
                ["correction", "Corrections"],
              ]}
            />
          </Field>
          <Field label="From (UTC day)" htmlFor="f-from">
            <TextInput id="f-from" type="date" value={filters.from} max={filters.to || undefined} onChange={(event) => setFilters({ from: event.target.value }, APPLIED_AT_ONCE)} />
          </Field>
          <Field label="To (UTC day, included)" htmlFor="f-to">
            <TextInput id="f-to" type="date" value={filters.to} min={filters.from || undefined} onChange={(event) => setFilters({ to: event.target.value }, APPLIED_AT_ONCE)} />
          </Field>
          <Field label="Contains" htmlFor="f-q">
            <SyncedInput id="f-q" name="q" value={filters.q} type="search" placeholder="title, reason, repository, model" autoComplete="off" />
          </Field>
        </FilterBar>
      </Surface>

      {list.error !== null && list.rows.length === 0 ? (
        <LoadFailed title="Could not read the runs" error={list.error} />
      ) : list.loading ? (
        <Loading />
      ) : (
        <Dimmed when={list.stale} className="space-y-3">
          {list.error !== null ? <StaleNotice error={list.error} /> : null}
          <DataTable
            columns={columnsOf(said, harnesses, active, names)}
            rows={list.rows}
            rowKey={(run) => run.run_id}
            caption="Runs"
            sort={sort}
            onSort={(next) => setFilters({ sort: next })}
            hasMore={list.hasMore}
            onLoadMore={list.loadMore}
            loadingMore={list.loadingMore}
            empty={
              filtered ? (
                <EmptyState
                  icon={SearchX}
                  title="No run matches these filters"
                  action={
                    <Button variant="outline" size="sm" onClick={() => setFilters(NO_FILTERS)}>
                      Clear filters
                    </Button>
                  }
                >
                  Widen the dates or clear a filter.
                </EmptyState>
              ) : (
                <EmptyBox />
              )
            }
          />
        </Dimmed>
      )}
    </Page>
  );
}
