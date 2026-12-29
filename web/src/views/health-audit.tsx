import { keepPreviousData, useQuery } from "@tanstack/react-query";

import type { OpAuditEntry, OpAuditList } from "@api/types";

import { DataTable, type Column } from "@/components/data-table";
import { Dimmed, Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code, PathList } from "@/components/ui/code";
import { Field, NativeSelect } from "@/components/ui/fields";
import { Section, Stack } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatDuration, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { auditTone } from "@/lib/tones";
import { useTitle } from "@/lib/title";
import { APPLIED_AT_ONCE, useUrlState } from "@/lib/url-state";

import { HealthFrame } from "./health-frame";

/** The last lines of `/var/log/abox/admin.jsonl` (root's file), read by `audit.list`. Arguments are never a secret. */

export const AUDIT_FILTERS = { n: "50" };
const COUNTS = ["50", "200", "1000"] as const;
const countOf = (value: string): number => Number((COUNTS as readonly string[]).includes(value) ? value : AUDIT_FILTERS.n);

export function tookText(ms: number): string {
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  return formatDuration(ms / 1000);
}

const argText = (key: string, value: unknown): string => `${key}=${typeof value === "string" ? value : JSON.stringify(value)}`;

/** The admin behind the CLI, or the web login: its 8-hex digest (never its token). */
function Who({ entry }: { entry: OpAuditEntry }) {
  if (entry.actor.session !== undefined) return <span className="whitespace-nowrap">login {entry.actor.session}</span>;
  return <span>{entry.actor.user ?? "—"}</span>;
}

const COLUMNS: Array<Column<OpAuditEntry>> = [
  { id: "ts", header: "When", width: "9rem", cell: (entry) => <Time value={entry.ts} className="whitespace-nowrap" /> },
  { id: "op", header: "Operation", cell: (entry) => <Code>{entry.op}</Code> },
  { id: "via", header: "Through", cell: (entry) => entry.via },
  { id: "who", header: "Who", cell: (entry) => <Who entry={entry} /> },
  {
    id: "args",
    header: "Arguments",
    cell: (entry) => {
      const named = Object.entries(entry.args ?? {});
      if (named.length === 0) return <span className="text-muted-foreground">—</span>;
      return (
        <PathList className="space-y-1 break-all">
          {named.map(([key, value]) => (
            <li key={key}>{argText(key, value)}</li>
          ))}
        </PathList>
      );
    },
  },
  {
    id: "outcome",
    header: "Outcome",
    width: "10rem",
    cell: (entry) => (
      <div className="space-y-1">
        <StatusBadge tone={auditTone(entry.outcome)}>{entry.outcome}</StatusBadge>
        {entry.detail !== undefined && entry.detail !== "" ? <p className="max-w-md text-label break-words text-muted-foreground">{entry.detail}</p> : null}
      </div>
    ),
  },
  { id: "ms", header: "Took", align: "right", width: "6rem", cell: (entry) => <span className="whitespace-nowrap">{tookText(entry.ms)}</span> },
];

export function AuditPage() {
  useTitle("Audit trail");
  const [filters, setFilters] = useUrlState(AUDIT_FILTERS);
  const n = countOf(filters.n);
  const query = useQuery({
    queryKey: ["audit", n],
    queryFn: () => api.op<OpAuditList>("audit.list", { n }),
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: false,
  });

  const header = (
    <Section
      icon={KIND_ICONS.audit}
      title="Audit trail"
      description="Every change made to the box from this page or the CLI, newest first. A line never contains a secret."
      actions={
        <>
          <Field label="Lines" htmlFor="a-n" className="w-36">
            <NativeSelect id="a-n" value={String(n)} onChange={(event) => setFilters({ n: event.target.value }, APPLIED_AT_ONCE)}>
              {COUNTS.map((count) => (
                <option key={count} value={count}>
                  The last {count}
                </option>
              ))}
            </NativeSelect>
          </Field>
          <Button variant="outline" className="self-end" onClick={() => void query.refetch()} disabled={query.isFetching}>
            {query.isFetching ? "Reading…" : "Read again"}
          </Button>
        </>
      }
    />
  );

  if (query.data === undefined) {
    return (
      <HealthFrame current="/health/audit">
        <Stack gap={6}>
          {header}
          {query.isPending ? <Loading /> : <LoadFailed title="Could not read the audit trail" error={query.error} />}
        </Stack>
      </HealthFrame>
    );
  }

  const view = query.data;
  const newest = [...view.entries].reverse();
  return (
    <HealthFrame current="/health/audit">
      <Stack gap={6}>
        {header}
        {query.isError ? <StaleNotice error={query.error} /> : null}
        <Dimmed when={query.isPlaceholderData}>
          {newest.length === 0 ? (
            <Alert title="No change recorded yet">The trail is empty. Nothing has been changed through the admin helper or the CLI since the trail began.</Alert>
          ) : (
            <div className="space-y-2">
              <DataTable columns={COLUMNS} rows={newest} rowKey={(entry) => `${entry.ts} ${entry.id} ${entry.op}`} caption="The audit trail" />
              <p className="text-label text-muted-foreground">
                From <Code>{view.file}</Code>
                {newest.length >= n ? `. These are its last ${plural(n, "line")}. Older lines are in the file.` : "."}
              </p>
            </div>
          )}
        </Dimmed>
      </Stack>
    </HealthFrame>
  );
}
