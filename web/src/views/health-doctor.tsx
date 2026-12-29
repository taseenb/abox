import { useQuery } from "@tanstack/react-query";
import { ChevronRight } from "lucide-react";
import { useState, type ReactNode } from "react";

import type { DoctorCheck, DoctorReport } from "@api/types";

import { LoadFailed } from "@/components/states";
import { NowProvider, Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Inline, Section, Stack } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatInt, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useNow } from "@/lib/live";
import { checkTone, TONES, type Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";

import { HealthFrame } from "./health-frame";

/** Run when asked, never on its own; the report lives in the query cache, nothing stored on the box. No repair and no
 * model request: those stay the CLI's. */

export const DOCTOR_MESSAGE =
  "The doctor checks this box: its services, accounts and files, the repository host's credential, each provider's key, the repositories and the extensions. It calls the repository host and the providers to check the credential and the keys. It changes nothing and takes up to two minutes.";

const GROUPS: Array<{ status: DoctorCheck["status"]; label: string; tone: Tone }> = [
  { status: "fail", label: "Failed checks", tone: "error" },
  { status: "warn", label: "Warnings", tone: "warn" },
  { status: "plan", label: "Planned checks", tone: "info" },
];

function Checks({ label, checks, bordered = true }: { label: string; checks: DoctorCheck[]; bordered?: boolean }) {
  return (
    <List label={label} bordered={bordered}>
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

function Report({ report }: { report: DoctorReport }) {
  const passed = report.checks.filter((check) => check.status === "ok");
  const counts: Array<[number, string, Tone]> = [
    [report.fail, `${formatInt(report.fail)} failed`, "error"],
    [report.warn, plural(report.warn, "warning"), "warn"],
    [report.plan, `${formatInt(report.plan)} planned`, "info"],
    [report.ok, `${formatInt(report.ok)} passed`, "ok"],
  ];
  return (
    <Stack gap={6}>
      <Inline role="group" aria-label="Counts">
        {counts
          .filter(([n]) => n > 0)
          .map(([, text, tone]) => (
            <StatusBadge key={text} tone={tone}>
              {text}
            </StatusBadge>
          ))}
      </Inline>
      {report.fail + report.warn + report.plan === 0 ? <Alert title="Every check passed">Nothing on the box needs attention.</Alert> : null}
      {GROUPS.map(({ status, label, tone }) => {
        const checks = report.checks.filter((check) => check.status === status);
        return checks.length > 0 ? (
          <Section key={status} icon={TONES[tone].icon} title={label}>
            <Checks label={label} checks={checks} />
          </Section>
        ) : null;
      })}
      {passed.length > 0 ? (
        <details className="kit-bordered group">
          <summary className="flex h-9 cursor-pointer list-none items-center gap-2 px-3 text-body font-medium text-foreground">
            <ChevronRight aria-hidden="true" className="size-4 text-muted-foreground transition-transform group-open:rotate-90" />
            {plural(passed.length, "check")} passed
          </summary>
          <div className="border-t">
            <Checks label="Passed checks" checks={passed} bordered={false} />
          </div>
        </details>
      ) : null}
    </Stack>
  );
}

function Running() {
  const [started] = useState(() => Date.now());
  const now = useNow(1000);
  return <>Running the checks… {Math.max(0, Math.round((now - started) / 1000))} s</>;
}

export function DoctorPage() {
  useTitle("Doctor");
  const query = useQuery({
    queryKey: ["doctor.report"],
    queryFn: () => api.op<DoctorReport>("doctor.report"),
    enabled: false,
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  const running = query.isFetching;
  let label: ReactNode = query.data !== undefined ? "Run the doctor again" : "Run the doctor";
  if (running) label = <Running />;
  return (
    <HealthFrame
      current="/health/doctor"
      aside={
        query.data !== undefined ? (
          <p className="text-label text-muted-foreground">
            <NowProvider>
              Last run <Time value={new Date(query.dataUpdatedAt).toISOString()} />
            </NowProvider>
          </p>
        ) : undefined
      }
    >
      <Stack gap={6}>
        <Section
          icon={KIND_ICONS.check}
          title="Doctor"
          description={DOCTOR_MESSAGE}
          actions={
            <Button onClick={() => void query.refetch()} disabled={running}>
              <KIND_ICONS.check aria-hidden="true" /> {label}
            </Button>
          }
        />
        {query.isError && !running ? <LoadFailed title="The doctor could not run" error={query.error} /> : null}
        {query.data !== undefined ? <Report report={query.data} /> : null}
      </Stack>
    </HealthFrame>
  );
}
