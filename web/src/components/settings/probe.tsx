import type { ProbeRecord } from "@api/types";

import { Time } from "@/components/time";
import { StatusBadge } from "@/components/ui/status";
import { plural } from "@/lib/format";

export function ProbeBadge({ probe }: { probe: ProbeRecord }) {
  if (probe.ok === null) return <StatusBadge tone="neutral">not testable</StatusBadge>;
  return probe.ok ? <StatusBadge tone="ok">passed</StatusBadge> : <StatusBadge tone="error">failed</StatusBadge>;
}

/** Never a value: the record holds none. */
export function ProbeLine({ probe, none = "Not tested yet." }: { probe: ProbeRecord | undefined; none?: string }) {
  if (probe === undefined) return <p className="text-meta text-muted-foreground">{none}</p>;
  const days = probe.expires_in_days;
  const troubled = (probe.repos ?? []).filter((repo) => repo.state !== "ok");
  return (
    <div className="space-y-1 text-meta text-muted-foreground" data-testid="probe">
      <p className="flex flex-wrap items-center gap-2">
        <ProbeBadge probe={probe} />
        <span>
          Last tested <Time value={probe.at} />
        </span>
        {probe.login !== undefined ? <span>as {probe.login}</span> : null}
        {probe.app !== undefined ? <span>App {probe.app}</span> : null}
        {days !== undefined ? <span className={days < 14 ? "text-warning" : undefined}>{days < 0 ? "expired" : `expires in ${plural(days, "day")}`}</span> : null}
      </p>
      {probe.repos !== undefined && probe.repos.length > 0 ? (
        <p>
          {troubled.length === 0
            ? `Reaches all ${plural(probe.repos.length, "repository", "repositories")}.`
            : `Cannot reach ${troubled.map((repo) => `${repo.slug} (${repo.state})`).join(", ")}.`}
        </p>
      ) : null}
      {probe.note !== undefined ? <p>{probe.note}</p> : null}
    </div>
  );
}
