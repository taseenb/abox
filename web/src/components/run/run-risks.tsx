import type { FileNames, RunDetail } from "@api/types";

import { FileNamesList } from "@/components/file-names";
import { Section } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { waitsForPush } from "@/lib/outcome";

const some = (files: FileNames | null): files is FileNames => files !== null && files.list.length + files.more > 0;

/**
 * The files of the run's change that a person looks at first: the security-sensitive ones, with who approved their
 * push, and the high-risk ones, which wait for nobody. The names are masked by agentd and shown as text.
 */
export function RunRisks({ detail }: { detail: RunDetail }) {
  const { guarded, high_risk: highRisk, approved_by: approvedBy, run } = detail;
  return (
    <>
      {some(guarded) ? (
        <Section
          icon={KIND_ICONS.diff}
          title="Security-sensitive changes"
          description="CI and ownership files. abox pushes them only when a person approves."
          actions={
            approvedBy !== null ? (
              <StatusBadge tone="ok">{`Approved by ${approvedBy}`}</StatusBadge>
            ) : waitsForPush(run) ? (
              <StatusBadge tone="warn">Waiting for approval</StatusBadge>
            ) : undefined
          }
        >
          <FileNamesList label="Security-sensitive files" files={guarded} />
        </Section>
      ) : null}
      {some(highRisk) ? (
        <Section icon={KIND_ICONS.diff} title="High-risk changes" description="Dependencies, containers, and release and deploy scripts. Review them with care.">
          <FileNamesList label="High-risk files" files={highRisk} />
        </Section>
      ) : null}
    </>
  );
}
