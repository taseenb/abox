import type { OverviewView } from "@api/types";
import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { BarSeries } from "@/components/charts/bar-series";
import { Ranked } from "@/components/charts/ranked";
import { HEADER_HEALTH_MS } from "@/components/controls/standby-switch";
import { Dormant, Lanes } from "@/components/look/lanes";
import { RunRows } from "@/components/look/run-agents";
import { Dimmed, EmptyBox, Loading, LoadFailed, StaleNotice } from "@/components/states";
import { StatCard } from "@/components/stat-card";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Field, NativeSelect } from "@/components/ui/fields";
import { Grid, PageHeader, Section, Stack, Surface } from "@/components/ui/layout";
import { Meter } from "@/components/ui/meter";
import { api } from "@/lib/api";
import { useExtensions } from "@/lib/config";
import { usePrompts } from "@/lib/prompts";
import { formatCount, formatDay, formatDuration, formatInt, formatUsd, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { pollOptions, useLive } from "@/lib/live";
import { flightWords } from "@/lib/live-words";
import { blockClassLabel } from "@/lib/outcome";
import { Link } from "@/lib/router";
import { orderRuns } from "@/lib/swarm";
import { TONES } from "@/lib/tones";
import { useTitle } from "@/lib/title";
import { useUrlState } from "@/lib/url-state";
import { wordsIn } from "@/lib/words";

const DEFAULT_DAYS = 14;
const MAX_DAYS = 90;
const OVERVIEW_FILTERS = { days: String(DEFAULT_DAYS) };
const WINDOWS = [7, 14, 30, 60, MAX_DAYS];
const NOT_ITEMISED = "(not itemised)";

export function windowOf(value: string): number {
  const days = Number(value);
  return /^\d{1,2}$/.test(value) && days >= 1 && days <= MAX_DAYS ? days : DEFAULT_DAYS;
}

// Series colours are chart tokens (index.css): the ink for delivered and input, the edge for "other" and output, the
// error colour for blocked (its tone).
const DELIVERED = "var(--chart-1)";
const BLOCKED = "var(--chart-3)";
const OTHER = "var(--chart-2)";

const percent = (part: number, whole: number): string => (whole === 0 ? "—" : `${Math.round((part / whole) * 100)}%`);

function Budget({ today }: { today: OverviewView["today"] }) {
  if (today.budget_usd === null) return <p className="text-label text-muted-foreground">No daily budget is set because the setting is 0.</p>;
  // rounded down: 99.5% of the budget is not "100%" (and not the danger tone) while there is still room
  const used = Math.floor((today.spend_usd / today.budget_usd) * 100);
  return (
    <div className="space-y-1">
      <Meter value={Math.min(100, used)} label="Today's spend against the daily budget" tone={used >= 100 ? "danger" : used >= 80 ? "warning" : "default"} className="h-1.5" />
      <p className="text-label text-muted-foreground">
        {used}% of {formatUsd(today.budget_usd)} a day
      </p>
    </div>
  );
}

/** Its own component: the live answer changes every poll, and the charts below must not redraw. */
function AgentsNow() {
  const { data: live, error } = useLive();
  const health = useQuery({ queryKey: ["health"], queryFn: api.health, refetchInterval: HEADER_HEALTH_MS });
  const runs = orderRuns(live?.runs ?? []);
  return (
    <Section icon={KIND_ICONS.agent} title="Agents" actions={<p className="text-meta text-muted-foreground tabular-nums">{flightWords(runs) || (live ? "Idle" : "")}</p>}>
      <Surface className="overflow-hidden">
        {live ? <Lanes runs={runs} slots={live.slots} queue={live.queue} requests={live.requests} sessions={live.sessions} view="above" said={live.words} standby={health.data?.paused ?? false} /> : <Dormant />}
        {!live && error ? <p className="p-3 text-meta text-muted-foreground">Could not read what the box is doing.</p> : null}
        {runs.length > 0 ? <RunRows runs={runs} wordsOf={(run) => wordsIn(live?.words, run.source)} /> : null}
      </Surface>
    </Section>
  );
}

/** The role of a contract agentd waits for, as a person names it (a contract it does not know: its id alone). */
const ROLES: Record<string, string> = { "agent-harness@1": "a harness", "repo-host@1": "a repo host" };

/**
 * agentd's own words, as `abox status` prints them, paused or not: the provider it waits for (it starts no work), and its
 * warnings; while it waits, a link to the page that adds one.
 */
function AgentdSays({ view: { waiting, warnings = [] } }: { view: OverviewView }) {
  if (waiting === undefined && warnings.length === 0) return null;
  const role = waiting !== undefined && ROLES[waiting] ? `${ROLES[waiting]} (${waiting})` : waiting;
  return (
    <Alert variant="warning" title={waiting !== undefined ? `agentd is waiting for ${role} and starts no work until then` : "Warnings from agentd"}>
      {warnings.length > 0 ? (
        <ul className="space-y-1">
          {warnings.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      ) : null}
      {waiting !== undefined ? (
        <p className="mt-2">
          <Link to="/config/extensions" className="underline">
            Add one in Configuration &gt; Extensions
          </Link>
          <Providers contract={waiting} />
        </p>
      ) : null}
    </Alert>
  );
}

/**
 * The catalog's extensions that provide the contract agentd waits for, by id in the ids' order (`ext.list`'s
 * `provides`); none known: nothing.
 */
function Providers({ contract }: { contract: string }) {
  const ids = (useExtensions().data?.extensions ?? [])
    .filter((x) => x.provides?.includes(contract) === true)
    .map((x) => x.id)
    .sort();
  return ids.length > 0 ? <>: {ids.join(" or ")}</> : null;
}

/** `prompts.list` is a helper process: asked at most every five minutes; a box that cannot answer says nothing here. */
function PromptsChanged() {
  const names = (usePrompts(300_000).data?.prompts ?? []).filter((p) => p.state === "yours, default changed").map((p) => p.name);
  if (names.length === 0) return null;
  return (
    <Alert variant="warning" title={`The abox default changed for ${names.length === 1 ? "your prompt" : "your prompts"} ${names.join(", ")}`}>
      {names.length === 1 ? "Yours was" : "Yours were"} written for an older default.{" "}
      <Link to="/config/prompts" className="underline">
        See what changed
      </Link>
      , then edit yours to follow it or keep yours unchanged.
    </Alert>
  );
}

export function OverviewPage() {
  useTitle("Overview");
  const [filters, setFilters] = useUrlState(OVERVIEW_FILTERS);
  const days = windowOf(filters.days);
  const query = useQuery({ queryKey: ["overview", days], queryFn: () => api.overview(days), placeholderData: keepPreviousData, ...pollOptions });
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });

  const header = (
    <PageHeader
      icon={KIND_ICONS.overview}
      title="Overview"
      description="What the agents did on this box, what it cost, and what blocked them."
      actions={
        <Field label="Window" htmlFor="o-days" className="w-40">
          <NativeSelect id="o-days" value={String(days)} onChange={(event) => setFilters({ days: event.target.value })}>
            {[...new Set([...WINDOWS, days])].sort((a, b) => a - b).map((option) => (
              <option key={option} value={option}>
                Last {option} days
              </option>
            ))}
          </NativeSelect>
        </Field>
      }
    />
  );

  if (query.data === undefined) {
    return (
      <Stack gap={6}>
        {header}
        {query.isPending ? <Loading /> : <LoadFailed title="Could not read the overview" error={query.error} />}
      </Stack>
    );
  }

  const view = query.data;
  const { totals, series } = view;
  const labels = series.map((day) => formatDay(day.day));
  const other = series.map((day) => Math.max(0, day.runs - day.delivered - day.blocked));
  const nothingInWindow = totals.runs === 0;
  const boxIsEmpty = meta.data !== undefined && meta.data.index.runs === 0;
  const hasUnitemised = view.cost_by_model.some((row) => row.model === NOT_ITEMISED);
  // the explorer's and the interpreter's spend, which no run holds; the cost per day stacks it over the runs'
  const side = series.map((day) => day.side_cost_usd);
  const sideTotal = side.reduce((sum, value) => sum + value, 0);
  const sideWords = sideTotal > 0 ? `${formatUsd(sideTotal)} explorer and interpreter` : null;
  const costHint = totals.runs === 0 ? (sideWords ?? "no runs") : [`${formatUsd(totals.cost_usd / totals.runs)} per run`, sideWords].filter(Boolean).join(" · ");
  const modelNotes = [
    sideTotal > 0 ? "A model's cost includes what the explorer and the interpreter spent on it." : null,
    hasUnitemised ? `${NOT_ITEMISED} is the cost of blocked runs: abox records what they cost in total, but not which model it went to.` : null,
  ].filter(Boolean);

  return (
    <Stack gap={6}>
      {header}
      {query.isError ? <StaleNotice error={query.error} /> : null}
      <PromptsChanged />
      <AgentdSays view={view} />
      <AgentsNow />
      {boxIsEmpty ? <EmptyBox /> : nothingInWindow ? <Alert title={`No runs in the last ${days} days`}>Choose a longer window, or look at <Link to="/runs" className="underline">all runs</Link>.</Alert> : null}

      <Dimmed when={query.isPlaceholderData} className="space-y-6">
        <section aria-labelledby="totals-heading" className="space-y-3">
          <h2 id="totals-heading" className="sr-only">
            Totals
          </h2>
          <Grid cols={4}>
          <StatCard label="Runs" icon={KIND_ICONS.runs} value={formatInt(totals.runs)} hint={`${totals.delivered} delivered · ${totals.blocked} blocked`} trend={{ values: series.map((d) => d.runs), label: "Runs per day (trend)" }} />
          <StatCard label="Delivered" icon={TONES.ok.icon} value={formatInt(totals.delivered)} hint={`${percent(totals.delivered, totals.runs)} of runs`} trend={{ values: series.map((d) => d.delivered), label: "Delivered per day (trend)" }} />
          <StatCard
            label="Blocked" icon={TONES.error.icon}
            value={formatInt(totals.blocked)}
            hint={`${percent(totals.blocked, totals.runs)} of runs · ${view.retried} retried`}
            trend={{ values: series.map((d) => d.blocked), color: BLOCKED, label: "Blocked per day (trend)" }}
          />
          <StatCard
            label="Cost" icon={KIND_ICONS.cost}
            value={formatUsd(totals.cost_usd + sideTotal)}
            hint={costHint}
            trend={{ values: series.map((d) => d.cost_usd + d.side_cost_usd), label: "Cost per day (trend)" }}
          />
          <StatCard
            label="Tokens" icon={KIND_ICONS.tokens}
            value={formatCount(totals.input_tokens + totals.output_tokens)}
            hint={`${formatCount(totals.input_tokens)} in · ${formatCount(totals.output_tokens)} out`}
            trend={{ values: series.map((d) => d.input_tokens + d.output_tokens), label: "Tokens per day (trend)" }}
          />
          <StatCard label="Duration (median)" icon={KIND_ICONS.time} value={formatDuration(view.duration_s.p50)} hint={`p90: ${formatDuration(view.duration_s.p90)}`} />
          <StatCard label="Retried" icon={KIND_ICONS.run} value={formatInt(view.retried)} hint="blocked runs that got another attempt" />
          <StatCard label="Today (UTC)" icon={KIND_ICONS.cost} value={formatUsd(view.today.spend_usd)}>
            <Budget today={view.today} />
          </StatCard>
          </Grid>
        </section>

        <section aria-label="Per day" className="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <Section icon={KIND_ICONS.runs} title="Runs per day" footer="Other: answered, needs-info, released, still running." boxed>
            <BarSeries
              ariaLabel="Runs per day, delivered, blocked and other"
              stacked
              integer
              labels={labels}
              series={[
                { name: "Delivered", values: series.map((d) => d.delivered), color: DELIVERED },
                { name: "Blocked", values: series.map((d) => d.blocked), color: BLOCKED },
                { name: "Other", values: other, color: OTHER },
              ]}
            />
          </Section>
          <Section icon={KIND_ICONS.cost} title="Cost per day" footer="By the UTC day a run started, or the explorer or the interpreter finished." boxed>
            <BarSeries
              ariaLabel="Cost per day, runs and the explorer and interpreter"
              stacked
              labels={labels}
              formatValue={formatUsd}
              series={[
                { name: "Runs", values: series.map((d) => d.cost_usd), color: DELIVERED },
                { name: "Explorer and interpreter", values: side, color: OTHER },
              ]}
            />
          </Section>
          <Section icon={KIND_ICONS.tokens} title="Tokens per day" boxed>
            <BarSeries
              ariaLabel="Tokens per day, input and output"
              stacked
              labels={labels}
              formatValue={formatCount}
              series={[
                { name: "Input", values: series.map((d) => d.input_tokens), color: DELIVERED },
                { name: "Output", values: series.map((d) => d.output_tokens), color: OTHER },
              ]}
            />
          </Section>
          <Section
            icon={TONES.error.icon}
            title="Blocked runs by cause"
            boxed
            footer={
              view.blocked_classes.length > 0 ? (
                <Link to="/runs?outcome=blocked" className="underline">
                  See the blocked runs
                </Link>
              ) : undefined
            }
          >
            {view.blocked_classes.length === 0 ? (
              <p className="text-body text-muted-foreground">No run was blocked in this window.</p>
            ) : (
              <Ranked label="Blocked runs by cause" rows={view.blocked_classes.map((row) => ({ key: row.class, label: blockClassLabel(row.class), value: row.count }))} />
            )}
          </Section>
        </section>

        <Section icon={KIND_ICONS.model} title="Cost per model" boxed footer={modelNotes.length > 0 ? modelNotes.join(" ") : undefined}>
          {view.cost_by_model.length === 0 ? (
            <p className="text-body text-muted-foreground">No cost was recorded in this window.</p>
          ) : (
            <Ranked
              label="Cost per model"
              format={formatUsd}
              rows={view.cost_by_model.map((row) => {
                const unitemised = row.model === NOT_ITEMISED;
                return {
                  key: row.model,
                  label: unitemised ? <Badge title="Blocked runs record a total cost but no per-model detail">{NOT_ITEMISED}</Badge> : row.model,
                  value: row.cost_usd,
                  // no session: the explorer's or the interpreter's spend only, a session count that means nothing
                  detail: unitemised || row.sessions === 0 ? undefined : plural(row.sessions, "session"),
                  muted: unitemised,
                };
              })}
            />
          )}
        </Section>
      </Dimmed>
    </Stack>
  );
}
