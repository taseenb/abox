import { useQuery } from "@tanstack/react-query";

import type { OpBackupStatus } from "@api/types";

import { Loading, LoadFailed } from "@/components/states";
import { Time } from "@/components/time";
import { Code } from "@/components/ui/code";
import { Section } from "@/components/ui/layout";
import { Description, DescriptionList } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";

/** The last whole-box backup: an admin-helper read (the archives are root's), asked once a minute. */

/** An archive older than this many hours is in the warning colour (the doctor warns past 48 too). */
export const BACKUP_STALE_H = 48;

export function BackupPanel() {
  const query = useQuery({
    queryKey: ["backup-status"],
    queryFn: () => api.op<OpBackupStatus>("backup.status"),
    staleTime: 60_000,
    refetchInterval: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  });
  const note = (
    <>
      Run <Code>sudo abox backup</Code> to make a backup, and <Code>sudo abox restore</Code> to restore one.
    </>
  );
  if (query.data === undefined) {
    return (
      <Section icon={KIND_ICONS.backup} title="Backup" footer={note}>
        {query.isPending ? <Loading>Asking the box…</Loading> : <LoadFailed title="Could not read the backup status" error={query.error} />}
      </Section>
    );
  }
  const view = query.data;
  const last = view.last;
  const stale = view.scheduled && last !== null && last.age_h > BACKUP_STALE_H;
  return (
    <Section icon={KIND_ICONS.backup} title="Backup" footer={note}>
      <DescriptionList label="Backup">
        <Description label="Nightly">
          <StatusBadge tone={view.scheduled ? "ok" : "neutral"}>{view.scheduled ? "on" : "off"}</StatusBadge>
        </Description>
        <Description label="Last">
          {last === null ? (
            <span className={view.scheduled ? "text-warning" : undefined}>none yet</span>
          ) : (
            <span className={stale ? "text-warning" : undefined} data-stale={stale ? "" : undefined}>
              <Time value={last.at} />
              {stale ? " (older than 2 days)" : null}
            </span>
          )}
        </Description>
        {last !== null ? (
          <>
            <Description label="Archive">
              <Code>{last.name}</Code>, {formatBytes(last.bytes)}
            </Description>
            <Description label="Parts">{last.problem !== undefined ? <span className="text-warning">{last.problem}</span> : last.parts.join(", ") || "—"}</Description>
          </>
        ) : null}
      </DescriptionList>
    </Section>
  );
}
