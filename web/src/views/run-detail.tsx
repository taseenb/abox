import type { RunDetail } from "@api/types";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ExternalLink } from "lucide-react";

import { RunActions } from "@/components/controls/run-actions";
import { Folded } from "@/components/folded";
import { Lane } from "@/components/look/lanes";
import { OutcomeBadge } from "@/components/outcome-badge";
import { RunDiff } from "@/components/run/run-diff";
import { RunRisks } from "@/components/run/run-risks";
import { RunTimeline } from "@/components/run/run-timeline";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Grid, PageHeader, Section, Stack, Surface } from "@/components/ui/layout";
import { Description, DescriptionList, List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api, ApiFailure } from "@/lib/api";
import { formatCount, formatDuration, formatUsd, relativeTime, shortChange } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { workedOn, workedWords } from "@/lib/lanes";
import { liveWords } from "@/lib/live-words";
import { POLL_MS, useLive, useNow } from "@/lib/live";
import { sessionName } from "@/lib/roles";
import { Link, useParams } from "@/lib/router";
import { runRepos } from "@/lib/runs-query";
import type { Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";
import { useUrlState } from "@/lib/url-state";
import { webHost } from "@/lib/web-host";
import { capital, useWords, type Words } from "@/lib/words";

import { RunTrail, TRAIL_FILTERS } from "./run-trail";

function ChangeLink({ url, change }: { url: string | null; change: string | null }) {
  const host = url !== null ? webHost(url) : null;
  if (url !== null && host !== null) {
    return (
      <a href={url} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 underline">
        {change ?? "open it"} <span className="text-label text-muted-foreground">({host})</span> <ExternalLink aria-hidden="true" className="size-3" />
      </a>
    );
  }
  if (url !== null) return <Code>{url}</Code>;
  return <>{change ?? "none"}</>;
}

/** What names the run's task: a link to where its source keeps it only when that is a web address (as the change's), else text. `says`: the link says where it goes. */
function TaskLink({ url, says = false, children }: { url: string | null; says?: boolean; children: string }) {
  const host = url !== null ? webHost(url) : null;
  if (url === null || host === null) return <span className="break-words">{children}</span>;
  return (
    <a href={url} target="_blank" rel="noreferrer noopener" title={says ? undefined : host} className={says ? "inline-flex items-center gap-1 hover:underline" : "break-words hover:underline"}>
      {children}
      {says ? (
        <>
          {" "}
          <span>({host})</span> <ExternalLink aria-hidden="true" className="size-3" />
        </>
      ) : null}
    </a>
  );
}

/** A run on a repo with no test command records "skipped": not a failure. Any other word reads as one. */
const testsTone = (status: string): Tone => (status === "passed" ? "ok" : status === "skipped" ? "neutral" : "error");

const blockedFields = (detail: RunDetail) => [...detail.stages].reverse().find((stage) => stage.stage === "blocked")?.fields;

const fullReason = (detail: RunDetail): string | null => {
  const reason = blockedFields(detail)?.reason;
  return typeof reason === "string" && reason !== "" ? reason : detail.run.reason;
};

/** The steps agentd wrote on the `blocked` line, the lines `abox history RUN` prints as `recover:`. */
const recoverSteps = (detail: RunDetail): string | null => {
  const steps = blockedFields(detail)?.recover;
  return typeof steps === "string" && steps.trim() !== "" ? steps.trim() : null;
};

/** What a run that carries out an approval did with the held run's change. */
const pushedWords = (outcome: string): string =>
  outcome === "delivered" || outcome === "corrected" ? "It pushed the change of run" : outcome === "running" ? "It is pushing the change of run" : "It did not push the change of run";

function RunAgents({ detail, words }: { detail: RunDetail; words: Words }) {
  const live = useLive().data?.runs.find((entry) => entry.run_id === detail.run.run_id);
  return (
    <Section
      icon={KIND_ICONS.agent}
      title="Agents"
      actions={
        <p className="text-meta text-muted-foreground">
          {live !== undefined ? liveWords(live, words) : workedWords(workedOn(detail))}
          {live?.last_activity_at ? (
            <>
              {" · last activity "}
              <Time value={live.last_activity_at} />
            </>
          ) : null}
        </p>
      }
    >
      <Surface className="overflow-hidden">
        <Lane detail={detail} live={live} words={words} />
      </Surface>
    </Section>
  );
}

export function RunDetailPage() {
  const { runId = "" } = useParams();
  const query = useQuery({
    queryKey: ["run", runId],
    queryFn: () => api.run(runId),
    refetchInterval: (q) => (q.state.data?.run.outcome === "running" ? POLL_MS : false),
  });
  const [filters, setFilters] = useUrlState(TRAIL_FILTERS);
  useTitle(query.data !== undefined ? query.data.run.thread : "Run");
  const words = useWords(query.data?.run.source);

  if (query.data === undefined) {
    if (query.isPending) return <Loading />;
    const failure = query.error instanceof ApiFailure ? query.error : null;
    const missing = failure?.status === 404;
    const matches = failure?.status === 409 ? (failure.matches ?? []) : null;
    return (
      <Stack gap={4}>
        <BackLink />
        {missing ? (
          <Alert title="There is no such run">
            The box has no run called <Code>{runId}</Code>. It may be older than the ledger the box keeps, or the link may be mistyped.
          </Alert>
        ) : matches !== null ? (
          <Alert title="Several runs end with this id">
            <Stack gap={2}>
              <p>
                <Code>{runId}</Code> is the end of {matches.length} run ids. Pick the run:
              </p>
              <ul className="space-y-1" aria-label="The runs it matches">
                {matches.map((id) => (
                  <li key={id}>
                    <Link to={`/runs/${encodeURIComponent(id)}`} className="underline">
                      {id}
                    </Link>
                  </li>
                ))}
              </ul>
            </Stack>
          </Alert>
        ) : (
          <LoadFailed title="Could not read this run" error={query.error} />
        )}
      </Stack>
    );
  }

  const detail = query.data;
  const { run } = detail;
  const active = run.outcome === "running";
  const reason = fullReason(detail);
  const steps = recoverSteps(detail);

  return (
    <Stack gap={6}>
      <Stack gap={3}>
        <BackLink />
        <PageHeader
          icon={KIND_ICONS.run}
          title={
            <TaskLink url={run.thread_url} says={run.title === null}>
              {run.title ?? run.thread}
            </TaskLink>
          }
          description={
            run.title !== null ? (
              <TaskLink url={run.thread_url} says>
                {run.thread}
              </TaskLink>
            ) : (
              `A run on ${run.project !== undefined ? `the project ${run.project} (${runRepos(run).join(", ")})` : run.repo}.`
            )
          }
          actions={
            <>
              <OutcomeBadge outcome={run.outcome} blockClass={run.block_class} words={words} />
              {run.kind === "correction" ? <Badge>correction</Badge> : null}
              {run.retried ? (
                <StatusBadge tone="info" title={`A later run exists on this ${words.thread}`}>
                  retried
                </StatusBadge>
              ) : null}
            </>
          }
        />
        <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-label text-muted-foreground">
          <Code>{run.run_id}</Code>
          <Link to={`/runs?thread=${encodeURIComponent(run.thread)}`} className="underline">
            all runs on this thread
          </Link>
          <DataAge at={query.dataUpdatedAt} active={active} />
        </p>
        <RunActions key={run.run_id} run={run} words={words} />
      </Stack>

      {query.isError ? <StaleNotice error={query.error} /> : null}
      {run.outcome === "blocked" && (reason !== null || steps !== null) ? (
        <Alert variant="danger" title="Why it stopped">
          <Stack gap={2}>
            {reason !== null ? <Folded text={reason} className="text-foreground" /> : null}
            {run.block_class !== null ? (
              <p className="text-label text-muted-foreground">
                Class: <Code>{run.block_class}</Code>
              </p>
            ) : null}
            {steps !== null ? (
              <div>
                <p className="font-medium text-foreground">What to do</p>
                <p className="break-words whitespace-pre-wrap text-foreground">{steps}</p>
              </div>
            ) : null}
          </Stack>
        </Alert>
      ) : null}
      {detail.caveat !== null ? (
        <Alert variant="warning" title="The totals are not complete">
          {detail.caveat}
        </Alert>
      ) : null}

      {detail.approves !== null ? (
        <Alert title="This run only pushed a change">
          {pushedWords(run.outcome)}{" "}
          <Link to={`/runs/${encodeURIComponent(detail.approves)}`} className="underline">
            {detail.approves}
          </Link>
          , which a person approved. It has no agent and no trail.
        </Alert>
      ) : null}

      <RunAgents detail={detail} words={words} />
      <RunTimeline detail={detail} words={words} onSession={detail.trail.available ? (session) => setFilters({ session }) : undefined} />

      <Grid cols={2} gap={6}>
        <Section icon={KIND_ICONS.run} title="Summary">
          <DescriptionList label="Summary">
            <Description label="Started">
              <Time value={run.started} />
            </Description>
            {run.project !== undefined ? (
              <>
                <Description label="Project">{run.project}</Description>
                <Description label="Repositories">
                  <span className="inline-flex flex-wrap gap-1">
                    {runRepos(run).map((repo) => (
                      <Code key={repo}>{repo}</Code>
                    ))}
                  </span>
                </Description>
              </>
            ) : null}
            <Description label="Duration">
              {formatDuration(run.duration_s)}
              {active ? " so far" : ""}
            </Description>
            <Description label="Cost">{formatUsd(run.cost_usd)}</Description>
            <Description label="Tokens">{run.tokens === null ? "—" : `${formatCount(run.tokens.input)} in · ${formatCount(run.tokens.output)} out`}</Description>
            <Description label="Harness">{run.harness !== undefined ? <Code>{run.harness}</Code> : "—"}</Description>
            <Description label="Models">
              {run.models.length === 0 ? (
                "—"
              ) : (
                <span className="inline-flex flex-wrap gap-1">
                  {run.models.map((model) => (
                    <Code key={model}>{model}</Code>
                  ))}
                </span>
              )}
            </Description>
            <Description label="Trigger">{run.trigger ?? "—"}</Description>
            <Description label={capital(words.change)}>
              <ChangeLink url={detail.change_url} change={run.change === null ? null : shortChange(run.change, run.repo)} />
            </Description>
          </DescriptionList>
        </Section>

        <Section icon={KIND_ICONS.check} title="Checks and review">
          <DescriptionList label="Checks and review">
            <Description label="Tests">
              {detail.tests === null ? "not run" : detail.tests.status !== null ? <StatusBadge tone={testsTone(detail.tests.status)}>{detail.tests.status}</StatusBadge> : "—"}
            </Description>
            {detail.tests !== null && detail.tests.validation.length > 0 ? (
              <Description label="Commands">
                <ul className="space-y-1">
                  {detail.tests.validation.map((check, index) => (
                    <li key={`${check.command}-${index}`} className="flex flex-wrap items-center gap-2">
                      <Code>{check.command}</Code>
                      <StatusBadge tone={check.code === 0 ? "ok" : "error"}>{check.code === null ? "no exit code" : `exit ${check.code}`}</StatusBadge>
                    </li>
                  ))}
                </ul>
              </Description>
            ) : null}
            <Description label="Review rounds">{detail.review.rounds ?? "—"}</Description>
            <Description label="Last verdict">{detail.review.last_verdict ?? "—"}</Description>
            {detail.review.limit !== null ? <Description label="Limit">{detail.review.limit}</Description> : null}
          </DescriptionList>
        </Section>
      </Grid>

      <Section icon={KIND_ICONS.agent} title="Agents' sessions" description="Each agent's conversation with its model, and what it cost.">
        {detail.sessions.length === 0 ? (
          <p className="text-body text-muted-foreground">The ledger lists no agent's session for this run. The run may have stopped before its agents started, or it may be from before abox recorded each session.</p>
        ) : (
          <List label="Agents' sessions">
            {detail.sessions.map((session) => (
              <Row
                key={session.id}
                icon={KIND_ICONS.agent}
                title={sessionName(session.agent, session.session)}
                meta={
                  <>
                    {session.model !== null ? <Code>{session.model}</Code> : null}{" "}
                    {session.tokens !== null ? `${formatCount(session.tokens.input)} in · ${formatCount(session.tokens.output)} out` : "no token count"}
                    {session.parent !== null ? " · child session" : ""}
                  </>
                }
                status={
                  session.unpriced ? (
                    <StatusBadge tone="warn" title="Tokens were used but no price is known for this model">
                      unpriced
                    </StatusBadge>
                  ) : undefined
                }
                value={formatUsd(session.cost_usd)}
                actions={
                  detail.trail.available ? (
                    <Button variant="outline" size="xs" onClick={() => setFilters({ session: session.id })}>
                      Show its trail
                    </Button>
                  ) : undefined
                }
              />
            ))}
          </List>
        )}
      </Section>

      <RunRisks detail={detail} />
      <RunDiff detail={detail} />

      <RunTrail key={run.run_id} runId={run.run_id} detail={detail} active={active} filters={filters} setFilters={setFilters} />
    </Stack>
  );
}

/** Its own component, so the one-second clock re-renders this line and not the trail. */
function DataAge({ at, active }: { at: number; active: boolean }) {
  const now = useNow(1000);
  return (
    <span>
      {active ? "refreshing by itself · " : ""}updated {relativeTime(at, now)}
    </span>
  );
}

function BackLink() {
  return (
    <Link to="/runs" className="inline-flex items-center gap-1 text-meta text-muted-foreground hover:text-foreground">
      <ArrowLeft aria-hidden="true" className="size-4" /> All runs
    </Link>
  );
}
