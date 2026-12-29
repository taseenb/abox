import { ConfigFrame } from "@/components/config/frame";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { skillRows, useSkills, type SkillRow } from "@/lib/skills";
import { useTitle } from "@/lib/title";

/** The box's skills store: read only; abox skills add|remove|sync change it from a terminal. */
export function ConfigSkillsPage() {
  useTitle("Skills");
  const query = useSkills();
  return (
    <ConfigFrame current="/config/skills">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the skills store" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <Section
            icon={KIND_ICONS.skill}
            title="Skills"
            description={
              <>
                Every agent reads these skills, whatever its harness. The store is <Code>{query.data.dir}</Code> and root owns it. The agents can read it but never write to it.
              </>
            }
            footer="Use a terminal to add, remove or sync skills, for example with abox skills add PATH or abox skills sync."
          >
            {query.data.skills.length === 0 ? (
              <EmptyState icon={KIND_ICONS.skill} title="No skill yet">
                Add one from a terminal with abox skills add PATH.
              </EmptyState>
            ) : (
              <List label="Skills">
                {skillRows(query.data).map((row) => (
                  <Skill key={row.name} row={row} />
                ))}
              </List>
            )}
          </Section>
        </>
      )}
    </ConfigFrame>
  );
}

/** Whose it is and where it came from under its name; whether the box holds what abox wrote (a hand edit is not) as
 * its status. */
function Skill({ row }: { row: SkillRow }) {
  return (
    <Row
      icon={KIND_ICONS.skill}
      title={row.name}
      meta={
        <>
          {row.description ? <span className="block">{row.description}</span> : null}
          <span className="block">
            <span>{row.owner}</span> · <span className="break-all">{row.source}</span>
          </span>
        </>
      }
      status={<StatusBadge tone={row.sync === "in sync" ? "ok" : "warn"}>{row.sync}</StatusBadge>}
    />
  );
}
