import type { StatsBy, StatsRow, StepStats } from "@api/types";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import type { LucideIcon } from "lucide-react";
import type { FormEvent, ReactNode } from "react";

import { Ranked } from "@/components/charts/ranked";
import { DataTable, type Column } from "@/components/data-table";
import { Dimmed, Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { EmptyState, FilterBar } from "@/components/ui/controls";
import { Field, NativeSelect, SyncedInput, TextInput } from "@/components/ui/fields";
import { Grid, Page, Section, Surface } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatCount, formatDay, formatDuration, formatInt, formatUsd, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { roleName } from "@/lib/roles";
import { roleColour, roleOf, stepName } from "@/lib/run-timeline";
import { useWords, type Words } from "@/lib/words";
import { useTitle } from "@/lib/title";
import { APPLIED_AT_ONCE, useUrlState } from "@/lib/url-state";

/** From the ledger alone, so a run whose trail was pruned still counts. */

export const STATS_FILTERS = { by: "model", measure: "cost", from: "", to: "", repo: "" };

const GROUPS: ReadonlyArray<readonly [StatsBy, string, string]> = [
  ["model", "Model", "model"],
  ["provider", "Provider", "provider"],
  ["role", "Role", "role"],
];
const GROUP_ICONS: Record<StatsBy, LucideIcon> = { model: KIND_ICONS.model, provider: KIND_ICONS.provider, role: KIND_ICONS.role };

type Measure = "cost" | "tokens" | "sessions" | "runs" | "median";

const tokensOf = (row: StatsRow): number => row.tokens.input + row.tokens.output + row.tokens.reasoning;

const MEASURES: Record<Measure, { label: string; icon: LucideIcon; value: (row: StatsRow) => number | null; format: (value: number) => string }> = {
  cost: { label: "Cost", icon: KIND_ICONS.cost, value: (row) => row.cost_usd, format: formatUsd },
  tokens: { label: "Tokens", icon: KIND_ICONS.tokens, value: tokensOf, format: formatCount },
  sessions: { label: "Sessions", icon: KIND_ICONS.agent, value: (row) => row.sessions, format: formatInt },
  runs: { label: "Runs", icon: KIND_ICONS.runs, value: (row) => row.runs, format: formatInt },
  median: { label: "Median session", icon: KIND_ICONS.time, value: (row) => row.median_session_s, format: formatDuration },
};

const byOf = (value: string): StatsBy => (GROUPS.some(([by]) => by === value) ? (value as StatsBy) : "model");
const measureOf = (value: string): Measure => (value in MEASURES ? (value as Measure) : "cost");
const UNKNOWN = "(unknown)";
/** The explorer's or the interpreter's spend only: no run, no session, cost alone (every session row has one). */
const sideOnly = (row: StatsRow): boolean => row.sessions === 0;

function rowColumns(by: StatsBy): Array<Column<StatsRow>> {
  const noun = GROUPS.find(([key]) => key === by)?.[1] ?? "Key";
  return [
    { id: "key", header: noun, cell: (row) => <span className={row.key === UNKNOWN ? "text-muted-foreground" : "break-words"}>{row.key}</span> },
    { id: "runs", header: "Runs", align: "right", width: "6rem", cell: (row) => formatInt(sideOnly(row) ? null : row.runs) },
    { id: "sessions", header: "Sessions", align: "right", width: "6rem", cell: (row) => formatInt(sideOnly(row) ? null : row.sessions) },
    {
      id: "cost",
      header: "Cost",
      align: "right",
      width: "12rem",
      cell: (row) => (
        <span className="inline-flex items-center gap-2 whitespace-nowrap">
          {row.unpriced > 0 ? (
            <StatusBadge tone="warn" title="These sessions used tokens but reported no price. Their cost is not in this total.">
              {formatInt(row.unpriced)} unpriced
            </StatusBadge>
          ) : null}
          {formatUsd(row.cost_usd)}
        </span>
      ),
    },
    {
      id: "tokens",
      header: "Tokens",
      align: "right",
      width: "10rem",
      cell: (row) =>
        sideOnly(row) ? (
          formatInt(null)
        ) : (
          <span className="whitespace-nowrap" title={`${formatInt(row.tokens.input)} in, ${formatInt(row.tokens.output)} out, ${formatInt(row.tokens.reasoning)} reasoning, ${formatInt(row.tokens.cache_read)} read from the cache`}>
            {formatCount(row.tokens.input)} in · {formatCount(row.tokens.output)} out
          </span>
        ),
    },
    { id: "median", header: "Median session", align: "right", width: "9rem", cell: (row) => formatDuration(row.median_session_s) },
  ];
}

const stepColumns = (w: Words): Array<Column<StepStats>> => [
  { id: "step", header: "Step", cell: (step) => stepName(step.step, w) },
  { id: "count", header: "Times", align: "right", width: "5rem", cell: (step) => formatInt(step.count) },
  { id: "failed", header: "Failed", align: "right", width: "5rem", cell: (step) => (step.failed > 0 ? <span className="text-destructive">{formatInt(step.failed)}</span> : "0") },
  { id: "median", header: "Median", align: "right", width: "6rem", cell: (step) => formatDuration(step.median_ms === null ? null : step.median_ms / 1000) },
  { id: "p90", header: "90th percentile", align: "right", width: "8rem", cell: (step) => formatDuration(step.p90_ms === null ? null : step.p90_ms / 1000) },
];

export function StatsPage() {
  useTitle("Statistics");
  const words = useWords();
  const [filters, setFilters] = useUrlState(STATS_FILTERS);
  const by = byOf(filters.by);
  const measure = measureOf(filters.measure);
  const params = { by, ...(filters.from !== "" ? { from: filters.from } : {}), ...(filters.to !== "" ? { to: filters.to } : {}), ...(filters.repo !== "" ? { repo: filters.repo } : {}) };
  const query = useQuery({ queryKey: ["stats", params], queryFn: () => api.stats(params), placeholderData: keepPreviousData });
  const filtered = filters.from !== "" || filters.to !== "" || filters.repo !== "";

  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setFilters({ repo: String(new FormData(event.currentTarget).get("repo") ?? "").trim() });
  };

  const choose = (
    <Surface className="p-4">
      <FilterBar
        label="Choose the statistics"
        onSubmit={onSubmit}
        actions={
          <>
            <Button type="submit">Apply</Button>
            {filtered ? (
              <Button type="button" variant="outline" onClick={() => setFilters({ from: "", to: "", repo: "" })}>
                Last 14 days, every repository
              </Button>
            ) : null}
          </>
        }
      >
        <Field label="Group by" htmlFor="s-by">
          <NativeSelect id="s-by" value={by} onChange={(event) => setFilters({ by: event.target.value }, APPLIED_AT_ONCE)}>
            {GROUPS.map(([key, label]) => (
              <option key={key} value={key}>
                {label}
              </option>
            ))}
          </NativeSelect>
        </Field>
        <Field label="Bars show" htmlFor="s-measure">
          <NativeSelect id="s-measure" value={measure} onChange={(event) => setFilters({ measure: event.target.value }, APPLIED_AT_ONCE)}>
            {(Object.keys(MEASURES) as Measure[]).map((key) => (
              <option key={key} value={key}>
                {MEASURES[key].label}
              </option>
            ))}
          </NativeSelect>
        </Field>
        <Field label="From (UTC day)" htmlFor="s-from">
          <TextInput id="s-from" type="date" value={filters.from} max={filters.to || undefined} onChange={(event) => setFilters({ from: event.target.value }, APPLIED_AT_ONCE)} />
        </Field>
        <Field label="To (UTC day, included)" htmlFor="s-to">
          <TextInput id="s-to" type="date" value={filters.to} min={filters.from || undefined} onChange={(event) => setFilters({ to: event.target.value }, APPLIED_AT_ONCE)} />
        </Field>
        <Field label="Repository" htmlFor="s-repo">
          <SyncedInput id="s-repo" name="repo" value={filters.repo} placeholder="OWNER/REPO" autoComplete="off" />
        </Field>
      </FilterBar>
    </Surface>
  );
  const page = (children: ReactNode) => (
    <Page icon={KIND_ICONS.stats} title="Statistics" description="What the agents cost and how long they took, per model, provider or role. The figures come from the ledger of runs: a run whose trail was pruned still counts, and your own sessions do not.">
      {choose}
      {children}
    </Page>
  );

  if (query.data === undefined) return page(query.isPending ? <Loading /> : <LoadFailed title="Could not read the statistics" error={query.error} />);

  const view = query.data;
  const noun = GROUPS.find(([key]) => key === view.by)?.[2] ?? "key";
  const { label, icon, value, format } = MEASURES[measure];
  const ranked = [...view.rows]
    .map((row) => ({ row, amount: value(row) }))
    .sort((a, b) => (b.amount ?? -1) - (a.amount ?? -1) || a.row.key.localeCompare(b.row.key));
  const unitemised = view.unitemised.runs > 0 || view.unitemised.cost_usd > 0;

  return page(
    <>
      {query.isError ? <StaleNotice error={query.error} /> : null}
      <Dimmed when={query.isPlaceholderData} className="space-y-6">
        <p className="text-meta text-muted-foreground">
          {formatDay(view.from)} to {formatDay(view.to)} (UTC days){view.repo !== null ? `, ${view.repo} only` : ", every repository"}.
        </p>
        <Grid cols={2} gap={6}>
          {view.rows.length === 0 ? (
            <EmptyState icon={KIND_ICONS.stats} title="No agent session in this period">
              The ledger records no agent session in these days{view.repo !== null ? " for this repository" : ""}. Widen the dates, or clear the repository.
            </EmptyState>
          ) : (
            <Section
              icon={icon}
              title={`${label} per ${noun}`}
              boxed
              footer={
                measure === "median"
                  ? "The median session time. It counts only sessions with a recorded span. The ledger has recorded spans since abox 0.8.3."
                  : measure === "tokens"
                    ? "Input, output and reasoning tokens."
                    : undefined
              }
            >
              <Ranked
                label={`${label} per ${noun}`}
                format={format}
                rows={ranked.map(({ row, amount }) => ({
                  key: row.key,
                  label: view.by === "role" && row.key !== UNKNOWN ? <span className="font-medium">{roleName(row.key)}</span> : row.key,
                  value: amount ?? 0,
                  detail: amount === null ? "no span recorded" : measure === "sessions" || sideOnly(row) ? undefined : plural(row.sessions, "session"),
                  muted: row.key === UNKNOWN,
                  ...(view.by === "role" ? { color: roleColour(roleOf(row.key)) } : {}),
                }))}
              />
            </Section>
          )}
          <Section icon={KIND_ICONS.run} title="Delivery steps" description="How long each step of the verification and the delivery took. A step that a shortcut skips is not counted.">
            {view.steps.length === 0 ? (
              <EmptyState icon={KIND_ICONS.run} title="No delivery step was recorded in this period" />
            ) : (
              <DataTable columns={stepColumns(words)} rows={view.steps} rowKey={(step) => step.step} caption="Delivery steps" />
            )}
          </Section>
        </Grid>
        {view.rows.length > 0 ? (
          <Section
            icon={GROUP_ICONS[view.by]}
            title={`Per ${noun}`}
            description={`Runs, sessions, cost, tokens and the median session, ${noun} by ${noun}.${view.rows.some(sideOnly) ? " The explorer and the interpreter have no run or session: only their cost counts." : ""}`}
          >
            <DataTable columns={rowColumns(view.by)} rows={view.rows} rowKey={(row) => row.key} caption={`Sessions per ${noun}`} />
          </Section>
        ) : null}
        {unitemised ? (
          <Alert title="Cost not assigned to a session">
            {formatUsd(view.unitemised.cost_usd)} of this period's cost is not in any row above. It comes from {plural(view.unitemised.runs, "run")} that list no session, and from the
            sessions past a ledger line's cap. A run lists no session when its ledger is from before sessions were itemised, or when it stopped before any agent started.
          </Alert>
        ) : null}
      </Dimmed>
    </>,
  );
}
