import { useQuery } from "@tanstack/react-query";
import type { HealthView, MetaView } from "@api/types";

import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Code } from "@/components/ui/code";
import { Grid, Section, Stack } from "@/components/ui/layout";
import { Description, DescriptionList, List, Row } from "@/components/ui/list";
import { Meter } from "@/components/ui/meter";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatBytes, parseSystemdTime } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { pollOptions } from "@/lib/live";
import { roleName } from "@/lib/roles";
import { Link } from "@/lib/router";
import { useHarnesses } from "@/lib/settings";
import { unitTone } from "@/lib/tones";
import { useTitle } from "@/lib/title";
import { harnessName } from "@/lib/words";

import { BackupPanel } from "./health-backup";
import { HealthFrame } from "./health-frame";
import { RetentionPanel } from "./health-retention";

/** Since when a unit is up: relative when systemd's text reads with certainty, else the box's text. */
function UnitSince({ text }: { text: string }) {
  const iso = parseSystemdTime(text);
  return iso !== null ? <Time value={iso} className="text-meta text-muted-foreground" /> : <span className="text-meta text-muted-foreground">since {text}</span>;
}

/** The harness runs use when they name none, by its extension's name (harness.show, as the Runs list names it), its id
 * in the title; the id until that answer comes, or when the list does not name it. */
function DefaultHarness({ id }: { id: string }) {
  const installed = useHarnesses().data?.harnesses;
  const names = new Map((installed ?? []).map((h) => [h.id, h.name] as const));
  return <span title={id}>{harnessName(id, names)}, for runs that name none</span>;
}

export function HealthPage() {
  useTitle("Health");
  const query = useQuery({ queryKey: ["health"], queryFn: api.health, ...pollOptions });
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: 60_000 });
  if (query.data === undefined) {
    return (
      <HealthFrame current="/health">
        {query.isPending ? <Loading /> : <LoadFailed title="Could not read the health of the box" error={query.error} />}
      </HealthFrame>
    );
  }
  // a refresh that fails keeps the last answer on screen, said out loud, instead of an error
  return (
    <HealthFrame
      current="/health"
      aside={
        <p className="text-label text-muted-foreground">
          Checked <Time value={query.data.generated_at} />
        </p>
      }
    >
      {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
      <Health view={query.data} retention={meta.data?.retention} />
    </HealthFrame>
  );
}

export function Health({ view, retention }: { view: HealthView; retention?: MetaView["retention"] | undefined }) {
  const sizeUsed = view.trails.max_bytes ? Math.min(100, Math.round((view.trails.bytes / view.trails.max_bytes) * 100)) : null;
  return (
    <Stack gap={6}>
      {view.warnings.length === 0 ? (
        <Alert title="Nothing needs attention">The services are running, agentd is sending heartbeats, and the disk has free space.</Alert>
      ) : (
        <ul className="space-y-2" aria-label="Warnings">
          {view.warnings.map((warning) => (
            <li key={warning}>
              <Alert variant="warning">{warning}</Alert>
            </li>
          ))}
        </ul>
      )}

      <Section icon={KIND_ICONS.unit} title="Services" description="The box's systemd units, and how long each one has been in its current state.">
        <List label="Services">
          {view.units.map((unit) => (
            <Row
              key={unit.name}
              icon={KIND_ICONS.unit}
              title={<span className="font-mono">{unit.name.replace(/\.service$/, "")}</span>}
              status={
                unit.idle === true ? (
                  <StatusBadge tone="neutral">idle (starts on use)</StatusBadge>
                ) : (
                  <StatusBadge tone={unitTone(unit.active_state)}>
                    {unit.active_state}
                    {unit.sub_state !== unit.active_state ? ` (${unit.sub_state})` : ""}
                  </StatusBadge>
                )
              }
              value={unit.since !== null ? <UnitSince text={unit.since} /> : undefined}
            />
          ))}
        </List>
      </Section>

      <Grid cols={2} gap={6}>
        <Section icon={KIND_ICONS.agent} title="agentd" description="The daemon that turns issues into runs.">
          <DescriptionList label="agentd">
            <Description label="State">
              <StatusBadge tone={view.agentd.state === "error" ? "error" : view.paused ? "paused" : view.agentd.state === "running" ? "running" : "neutral"}>{view.paused ? "standby" : view.agentd.state}</StatusBadge>
            </Description>
            <Description label="Runs">
              {view.agentd.runs.length > 0 ? view.agentd.runs.map((run) => `${run.thread} · ${run.phase}`).join(", ") : "—"}
            </Description>
            <Description label="Heartbeat">{view.agentd.heartbeat !== null ? <Time value={view.agentd.heartbeat} /> : "none"}</Description>
            <Description label="Queue">{view.queue_len ?? "—"}</Description>
            {view.rate_limit !== null ? (
              <Description label="Rate limit">
                until <Time value={view.rate_limit.until} /> ({view.rate_limit.attempts} {view.rate_limit.attempts === 1 ? "attempt" : "attempts"})
              </Description>
            ) : null}
            {view.agentd.error !== null ? <Description label="Error">{view.agentd.error}</Description> : null}
          </DescriptionList>
        </Section>

        <Section
          icon={KIND_ICONS.service}
          title="Agent server"
          description={
            <>
              The server of the harness that runs use when they name none. A run on another harness connects to that harness's own: <Link to="/health/harnesses">Harnesses</Link> shows
              each one.
            </>
          }
        >
          <DescriptionList label="Agent server">
            <Description label="Harness">{view.server.harness !== undefined ? <DefaultHarness id={view.server.harness} /> : "none"}</Description>
            <Description label="Address">{view.server.url !== null ? <Code>{view.server.url}</Code> : "—"}</Description>
            <Description label="Version">{view.server.version ?? "—"}</Description>
            <Description label="Process">{view.server.pid ?? "—"}</Description>
          </DescriptionList>
        </Section>

        <Section icon={KIND_ICONS.disk} title="Disk and trails">
          <DescriptionList label="Disk and trails">
            <Description label="Disk free">
              {formatBytes(view.disk.free_bytes)} of {formatBytes(view.disk.total_bytes)}
            </Description>
            <Description label="Trails">
              {formatBytes(view.trails.bytes)}
              {view.trails.max_bytes !== null ? ` of ${formatBytes(view.trails.max_bytes)}` : ""}
            </Description>
            {sizeUsed !== null ? (
              <Description label="Cap used">
                <Meter value={sizeUsed} label="Trail size against its cap" tone={sizeUsed >= 100 ? "danger" : "default"} />
              </Description>
            ) : null}
            <Description label="Write errors">
              {view.trails.errors === null ? "—" : <StatusBadge tone={view.trails.errors > 0 ? "warn" : "ok"}>{view.trails.errors}</StatusBadge>}
            </Description>
          </DescriptionList>
        </Section>

        <RetentionPanel trails={view.trails} retention={retention} paused={view.paused} />

        <BackupPanel />

        <Section
          icon={KIND_ICONS.model}
          title="Models"
          description="The model each role runs on."
          actions={view.models_unchecked === true ? <StatusBadge tone={view.paused ? "paused" : "neutral"}>{view.paused ? "standby" : "unchecked"}</StatusBadge> : undefined}
        >
          {view.model_problem !== null ? <Alert variant="danger">{view.model_problem}</Alert> : null}
          {view.models !== null ? (
            <DescriptionList label="Models">
              {Object.entries(view.models).map(([role, model]) => (
                <Description key={role} label={roleName(role)}>
                  <Code>{model}</Code>
                </Description>
              ))}
            </DescriptionList>
          ) : view.model_problem === null ? (
            <p className="text-body text-muted-foreground">No model information.</p>
          ) : null}
          {view.models !== null && view.models_unchecked === true ? (
            <p className="text-meta text-muted-foreground">
              {view.paused
                ? "These are the configured models. The box is on standby, so its harness has not checked them yet."
                : "These are the configured models. The harness is idle (it starts on use), so agentd checks them at its first run."}
            </p>
          ) : null}
        </Section>
      </Grid>
    </Stack>
  );
}
