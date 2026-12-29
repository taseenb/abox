import { Pencil, Plus, TextCursorInput, Trash2 } from "lucide-react";
import { useState, type ReactNode } from "react";

import type { OpProject, OpProjects } from "@api/types";

import { ConfigFrame, SaidNotice, type Said } from "@/components/config/frame";
import { FreshFirst } from "@/components/config/fresh";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { ProjectDialog, RenameDialog } from "@/components/config/project-dialog";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { Menu } from "@/components/ui/overlay";
import { StatusBadge } from "@/components/ui/status";
import { useProjects } from "@/lib/config";
import { plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useWords } from "@/lib/words";
import { useTitle } from "@/lib/title";

export function ConfigProjectsPage() {
  useTitle("Projects");
  const query = useProjects();
  const [said, setSaid] = useState<Said | null>(null);
  const [adding, setAdding] = useState(false);
  const add = (
    <Button variant="outline" size="xs" onClick={() => setAdding(true)}>
      <Plus aria-hidden="true" />
      Add a project
    </Button>
  );
  const done = (said: Said) => {
    setAdding(false);
    setSaid(said);
  };
  return (
    <ConfigFrame current="/config/projects">
      <SaidNotice said={said} />
      {adding ? (
        <FreshFirst onClose={() => setAdding(false)}>
          <ProjectDialog onClose={() => setAdding(false)} onSaid={done} />
        </FreshFirst>
      ) : null}
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <>
            <LoadFailed title="Could not list the projects" error={query.error} />
            {add}
          </>
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <Projects view={query.data} onSaid={setSaid} add={add} />
        </>
      )}
    </ConfigFrame>
  );
}

function Projects({ view, onSaid, add }: { view: OpProjects; onSaid: (said: Said) => void; add: ReactNode }) {
  const [editing, setEditing] = useState<OpProject | null>(null);
  const [removing, setRemoving] = useState<OpProject | null>(null);
  const [renaming, setRenaming] = useState<OpProject | null>(null);
  const [applying, setApplying] = useState<OpProject | null>(null);
  const empty = view.projects.length === 0;
  const words = useWords();
  return (
    <Section
      icon={KIND_ICONS.project}
      title="Projects"
      description="Groups of configured repositories, each under a name of its own."
      actions={empty ? undefined : add}
      footer={
        <>
          Stored in <Code>{view.file}</Code>. A change shows its plan first. Then the box applies it.
        </>
      }
    >
      {empty ? (
        <EmptyState icon={KIND_ICONS.project} title="No project yet" action={add}>
          A project groups configured repositories under one name. Each {words.thread} on any of them starts one task for the project. Each repository the
          task changes gets its own draft {words.change}. Your own session can open the whole project too.
        </EmptyState>
      ) : (
        <List label="Projects">
          {view.projects.map((project) => (
            <ProjectRow
              key={project.name}
              project={project}
              onEdit={() => setEditing(project)}
              onRename={() => setRenaming(project)}
              onApply={() => setApplying(project)}
              onRemove={() => setRemoving(project)}
            />
          ))}
        </List>
      )}
      {editing !== null ? (
        <FreshFirst onClose={() => setEditing(null)}>
          <ProjectDialog
            project={editing}
            onClose={() => setEditing(null)}
            onSaid={(said) => {
              setEditing(null);
              onSaid(said);
            }}
          />
        </FreshFirst>
      ) : null}
      {renaming !== null ? (
        <FreshFirst onClose={() => setRenaming(null)}>
          <RenameDialog
            project={renaming}
            onClose={() => setRenaming(null)}
            onSaid={(said) => {
              setRenaming(null);
              onSaid(said);
            }}
          />
        </FreshFirst>
      ) : null}
      {applying !== null ? (
        <PlannedDialog
          title={`Apply the project ${applying.name}?`}
          op="projects.set"
          args={{ name: applying.name }}
          onClose={() => setApplying(null)}
          onApplied={(result) => {
            setApplying(null);
            onSaid(appliedText(result, `The project ${applying.name} is applied as configured`));
          }}
        >
          <p>The box runs the project as it is written in the configuration.</p>
        </PlannedDialog>
      ) : null}
      {removing !== null ? (
        <PlannedDialog
          title={`Remove the project ${removing.name}?`}
          op="projects.remove"
          args={{ name: removing.name }}
          apply="Remove"
          variant="danger"
          onClose={() => setRemoving(null)}
          onApplied={(result) => {
            setRemoving(null);
            onSaid(appliedText(result, `The project ${removing.name} is removed`));
          }}
        >
          <p>Its repositories stay configured. Only the project is removed.</p>
        </PlannedDialog>
      ) : null}
    </Section>
  );
}

/** Its members and its numbers as written; the timeout its members give when it has none of its own. */
function ProjectRow({ project, onEdit, onRename, onApply, onRemove }: { project: OpProject; onEdit: () => void; onRename: () => void; onApply: () => void; onRemove: () => void }) {
  const timeout =
    project.timeout_min !== undefined
      ? `timeout ${plural(project.timeout_min, "minute")}`
      : project.effective_timeout_min !== undefined
        ? `timeout ${plural(project.effective_timeout_min, "minute")} (its repositories' largest)`
        : null;
  return (
    <Row
      icon={KIND_ICONS.project}
      title={<span className="font-mono">{project.name}</span>}
      meta={
        <span className="flex flex-wrap gap-x-4 gap-y-1">
          <span>
            {project.repos.map((slug) => (
              <Code key={slug} className="mr-1">
                {slug}
              </Code>
            ))}
          </span>
          {project.max_parallel_runs !== undefined ? <span>parallel runs {project.max_parallel_runs}</span> : null}
          {timeout !== null ? <span>{timeout}</span> : null}
          {project.harness !== undefined ? (
            <span>
              harness <Code>{project.harness}</Code>
            </span>
          ) : null}
        </span>
      }
      value={project.deployed ? undefined : <StatusBadge tone="warn">not applied yet</StatusBadge>}
      actions={
        <>
          {project.deployed ? null : (
            <Button variant="outline" size="xs" onClick={onApply}>
              Apply
            </Button>
          )}
          <Button variant="outline" size="xs" onClick={onEdit}>
            <Pencil aria-hidden="true" />
            Edit
          </Button>
          <Menu label={`More for ${project.name}`} items={[
              { label: "Rename", icon: TextCursorInput, onSelect: onRename },
              { label: "Remove", icon: Trash2, danger: true, onSelect: onRemove },
            ]} />
        </>
      }
    />
  );
}
