import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import type { OpHarnessState, OpHarnessStatus, OpHarnessUnit } from "@api/types";

import { Loading, LoadFailed } from "@/components/states";
import { NowProvider, Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Section, Stack } from "@/components/ui/layout";
import { Description, DescriptionList, List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatBytes, formatUsd, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useNow } from "@/lib/live";
import { roleName } from "@/lib/roles";
import { Link } from "@/lib/router";
import { checkTone, TONES, type Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";

import { HealthFrame } from "./health-frame";

/**
 * Each harness on the box, by name (harness.status, `abox harness status`'s facts). The overview loads with
 * the tab and asks no harness (an idle one stays idle); the checks run the doctor when asked and keep its rows about
 * each harness that are not ok. Nothing is stored: the answers live in the query cache.
 */

export const HARNESSES_MESSAGE =
  "Each harness on the box: its version, its service, the credential and models its runs use, and today's work. Reading it wakes no harness.";
export const CHECKS_MESSAGE =
  "The checks run the doctor and keep its rows about each harness. They call the providers to check the keys, change nothing and take up to two minutes.";

const UNIT_WORDS: Record<string, [string, Tone]> = {
  active: ["active", "ok"],
  idle: ["idle (starts on use)", "neutral"],
  inactive: ["inactive", "neutral"],
  failed: ["failed", "error"],
  missing: ["missing", "error"],
};

function Unit({ unit }: { unit: OpHarnessUnit }) {
  const [word, tone] = UNIT_WORDS[unit.state] ?? [unit.state, "warn"];
  return (
    <>
      <StatusBadge tone={tone}>{word}</StatusBadge> <span className="font-mono text-meta text-muted-foreground">{unit.unit.replace(/\.service$/, "")}</span>
      {unit.memory_bytes !== undefined && unit.memory_bytes > 0 && <span className="text-meta text-muted-foreground"> · {formatBytes(unit.memory_bytes)}</span>}
    </>
  );
}

/** What its runs use, from the configuration (no key is read), and a sign-in's end from its file: the CLI's words. */
export function credentialWords(h: OpHarnessState): ReactNode {
  const c = h.credential;
  if (c === undefined) return <span className="text-muted-foreground">none (no model)</span>;
  if (c.mode === "sign-in") return signinWords(h.signin);
  if (c.mode === "api-key") return "API key";
  if (c.mode === "none") return <StatusBadge tone="warn">no key</StatusBadge>;
  const providers = c.providers ?? [];
  return `${providers.length === 1 ? "key" : "keys"}: ${providers.join(", ")}`;
}

/** A sign-in's words: with the date it ends (UTC), or a warning when it ended or the harness is not signed in. */
function signinWords(s: OpHarnessState["signin"]): ReactNode {
  const date = (s?.ends_at ?? "").slice(0, 10);
  if (s?.state === "until" && date !== "") return `signed in (subscription) until ${date}`;
  if (s?.state === "ended" && date !== "") return <StatusBadge tone="warn">sign-in ended on {date}</StatusBadge>;
  if (s?.state === "none") return <StatusBadge tone="warn">not signed in</StatusBadge>;
  return "signed in (subscription)";
}

/** The sessions open on it, its runs now and ended today, and today's spend. */
export function activityWords(h: OpHarnessState): string {
  const sessions = h.sessions === 0 ? "no session open" : plural(h.sessions, "session open", "sessions open");
  let runs = h.runs.running === 0 ? "no run now" : plural(h.runs.running, "run now", "runs now");
  if (h.runs.ended_today > 0) runs += `, ${h.runs.ended_today} ended today`;
  return [sessions, runs, `${formatUsd(h.runs.spend_today_usd)} today`].join(" · ");
}

function Models({ h }: { h: OpHarnessState }) {
  if (h.models.length === 0) return <span className="text-muted-foreground">none</span>;
  return (
    <ul className="space-y-1">
      {h.models.map((r) => (
        <li key={r.role}>
          <span className="text-muted-foreground">{roleName(r.role)}</span>{" "}
          {r.uses_default === true ? (
            <span className="text-muted-foreground">= default</span>
          ) : r.ref === undefined || r.ref === "" ? (
            <StatusBadge tone="warn">not set</StatusBadge>
          ) : (
            <>
              <Code>{r.ref}</Code>
              {r.variant !== undefined ? ` ${r.variant}` : ""}
              {r.key === "missing" ? (
                <>
                  {" "}
                  <StatusBadge tone="warn">no key</StatusBadge>
                </>
              ) : null}
            </>
          )}
        </li>
      ))}
    </ul>
  );
}

function Pins({ h }: { h: OpHarnessState }) {
  if (h.pins.length === 0) return <span className="text-muted-foreground">none</span>;
  return (
    <ul className="space-y-1">
      {h.pins.map((p) => (
        <li key={p.name}>
          <Code>{p.name}</Code> {p.version}
          {p.installed === "" ? (
            <>
              {" "}
              <StatusBadge tone="error">not installed</StatusBadge>
            </>
          ) : !p.pinned ? (
            <>
              {" "}
              <StatusBadge tone="warn">installed {p.installed}</StatusBadge>
            </>
          ) : null}
        </li>
      ))}
    </ul>
  );
}

/** The cheap facts gone wrong, each with its fix; a missing key the doctor's rows name is said once, by them. */
function Problems({ h }: { h: OpHarnessState }) {
  const problems: Array<{ key: string; tone: "warning" | "danger"; text: ReactNode }> = [];
  for (const provider of h.missing_keys) {
    if ((h.checks ?? []).some((c) => c.name === `provider ${provider}`)) continue;
    problems.push({ key: `key ${provider}`, tone: "warning", text: <>No key for {provider}: the roles on its models cannot run. Add it in <Link to="/settings/providers">Providers</Link>.</> });
  }
  const signin = h.credential?.mode === "sign-in" ? h.signin : undefined;
  const signinSaid = (h.checks ?? []).some((c) => h.credential?.providers?.some((p) => c.name === `provider ${p}`) === true);
  if ((signin?.state === "ended" || signin?.state === "none") && !signinSaid) {
    const why = signin.state === "ended" ? `Its sign-in ended on ${(signin.ends_at ?? "").slice(0, 10)}.` : "It is not signed in.";
    problems.push({ key: "signin", tone: "warning", text: <>{why} Run <Code>sudo abox harness login {h.id}</Code> on the box.</> });
  }
  if (h.credential === undefined) {
    problems.push({ key: "model", tone: "warning", text: <>No model, so it runs nothing. Choose one in <Link to="/settings/models">Models</Link>.</> });
  }
  if (h.service.state === "failed") problems.push({ key: "failed", tone: "danger", text: "Its service failed. The checks say why." });
  if (h.service.state === "missing") problems.push({ key: "missing", tone: "danger", text: <>Its service is missing. Run <Code>sudo abox config sync</Code> on the box to write it.</> });
  if (problems.length === 0) return null;
  return (
    <ul className="space-y-2" aria-label={`${h.name}'s problems`}>
      {problems.map((p) => (
        <li key={p.key}>
          <Alert variant={p.tone}>{p.text}</Alert>
        </li>
      ))}
    </ul>
  );
}

function Checks({ h }: { h: OpHarnessState }) {
  const checks = h.checks ?? [];
  if (checks.length === 0) return <p className="text-body text-muted-foreground">The doctor found nothing wrong with {h.name}.</p>;
  return (
    <List label={`${h.name}'s checks`}>
      {checks.map((check, i) => (
        <Row
          key={`${check.name} ${i}`}
          icon={TONES[checkTone(check.status)].icon}
          title={check.name}
          meta={check.detail !== "" ? check.detail : undefined}
          status={<StatusBadge tone={checkTone(check.status)}>{check.status}</StatusBadge>}
        />
      ))}
    </List>
  );
}

export function HarnessBlock({ h, checked }: { h: OpHarnessState; checked: boolean }) {
  return (
    <Section
      icon={KIND_ICONS.harness}
      title={
        <>
          {h.name} {h.default ? <StatusBadge tone="info">runs that name none</StatusBadge> : null}
        </>
      }
      description={<Code>{h.id}</Code>}
    >
      <DescriptionList label={h.name}>
        <Description label="Version">{h.version !== "" ? h.version : "not recorded"}</Description>
        <Description label="Service">
          <Unit unit={h.service} />
        </Description>
        <Description label="Your own sessions' server">
          <Unit unit={h.server} />
        </Description>
        <Description label="Credential">{credentialWords(h)}</Description>
        <Description label="Models">
          <Models h={h} />
        </Description>
        <Description label="Pins">
          <Pins h={h} />
        </Description>
        <Description label="Activity">{activityWords(h)}</Description>
        <Description label="Plugins">{h.plugins.length > 0 ? h.plugins.join(", ") : "none"}</Description>
        <Description label="MCP servers">{h.mcp_servers.length > 0 ? h.mcp_servers.join(", ") : "none"}</Description>
        {h.unwired.length > 0 ? (
          <Description label="Not wired">
            {h.unwired.join(", ")} <span className="text-muted-foreground">· they give {h.name} nothing</span>
          </Description>
        ) : null}
      </DescriptionList>
      <Problems h={h} />
      {checked ? <Checks h={h} /> : null}
    </Section>
  );
}

function Running() {
  const [started] = useState(() => Date.now());
  const now = useNow(1000);
  return <>Running the checks… {Math.max(0, Math.round((now - started) / 1000))} s</>;
}

export function HarnessesPage() {
  useTitle("Harnesses");
  const overview = useQuery({ queryKey: ["harness.status"], queryFn: () => api.op<OpHarnessStatus>("harness.status"), staleTime: 30_000, refetchOnWindowFocus: false });
  const checks = useQuery({
    queryKey: ["harness.status", "checks"],
    queryFn: () => api.op<OpHarnessStatus>("harness.status", { checks: true }),
    enabled: false,
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  const running = checks.isFetching;
  let label: ReactNode = checks.data !== undefined ? "Run the checks again" : "Run the checks";
  if (running) label = <Running />;
  const shown = checks.data ?? overview.data;
  return (
    <HealthFrame
      current="/health/harnesses"
      aside={
        checks.data !== undefined ? (
          <p className="text-label text-muted-foreground">
            <NowProvider>
              Checked <Time value={new Date(checks.dataUpdatedAt).toISOString()} />
            </NowProvider>
          </p>
        ) : undefined
      }
    >
      <Stack gap={6}>
        <Section
          icon={KIND_ICONS.harness}
          title="Harnesses"
          description={
            <>
              {HARNESSES_MESSAGE} {CHECKS_MESSAGE}
            </>
          }
          actions={
            shown !== undefined && shown.harnesses.length > 0 ? (
              <Button onClick={() => void checks.refetch()} disabled={running}>
                <KIND_ICONS.check aria-hidden="true" /> {label}
              </Button>
            ) : undefined
          }
        />
        {checks.isError && !running ? <LoadFailed title="The checks could not run" error={checks.error} /> : null}
        {shown === undefined ? (
          overview.isPending ? <Loading /> : <LoadFailed title="Could not read the harnesses" error={overview.error} />
        ) : shown.harnesses.length === 0 ? (
          <Alert title="This box has no harness">
            Add one in <Link to="/config/extensions">Extensions</Link>: runs and your own sessions need one.
          </Alert>
        ) : (
          [...shown.harnesses].sort((a, b) => a.name.localeCompare(b.name)).map((h) => <HarnessBlock key={h.id} h={h} checked={shown.checked === true} />)
        )}
      </Stack>
    </HealthFrame>
  );
}
