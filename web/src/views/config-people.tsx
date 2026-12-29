import { useQuery } from "@tanstack/react-query";
import { Plus, Trash2, UserPlus } from "lucide-react";
import { useState, type ReactNode } from "react";

import type { OpPeopleList, OpPeopleListEntry, OpPerson, RefusalView } from "@api/types";

import { ConfigFrame, SaidNotice, type Said } from "@/components/config/frame";
import { FreshFirst } from "@/components/config/fresh";
import { listName, PersonDialog } from "@/components/config/person-dialog";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Section, Stack } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { Menu } from "@/components/ui/overlay";
import { StatusBadge } from "@/components/ui/status";
import { api } from "@/lib/api";
import { usePeople } from "@/lib/config";
import { absoluteTime } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useTitle } from "@/lib/title";

type Start = { name?: string; ids?: string[]; project?: string };

/** What a remove takes out: a person by name, or one of a person's ids; from the box's list or a project's. */
interface Removal {
  person: OpPerson;
  id?: string;
  project?: string;
}

export function ConfigPeoplePage() {
  useTitle("People");
  const query = usePeople();
  const [said, setSaid] = useState<Said | null>(null);
  const [adding, setAdding] = useState<Start | null>(null);
  const add = (start: Start = {}) => (
    <Button variant="outline" size="xs" onClick={() => setAdding(start)}>
      <Plus aria-hidden="true" />
      Add a person
    </Button>
  );
  const done = (said: Said) => {
    setAdding(null);
    setSaid(said);
  };
  return (
    <ConfigFrame current="/config/people">
      <SaidNotice said={said} />
      {adding !== null ? (
        <FreshFirst onClose={() => setAdding(null)}>
          <PersonDialog start={adding} onClose={() => setAdding(null)} onSaid={done} />
        </FreshFirst>
      ) : null}
      <Stack gap={8}>
        {query.data === undefined ? (
          query.isPending ? (
            <Loading />
          ) : (
            <>
              <LoadFailed title="Could not list the people" error={query.error} />
              {add()}
            </>
          )
        ) : (
          <>
            {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
            <People view={query.data} onSaid={setSaid} add={add} />
          </>
        )}
        <Refusals onAdd={(refusal) => setAdding({ name: refusal.name, ids: [refusal.person] })} />
      </Stack>
    </ConfigFrame>
  );
}

function People({ view, onSaid, add }: { view: OpPeopleList; onSaid: (said: Said) => void; add: (start?: Start) => ReactNode }) {
  const [removing, setRemoving] = useState<Removal | null>(null);
  return (
    <>
      {view.lists.map((list) => (
        <PeopleList key={list.project ?? ""} list={list} file={view.file} add={add} onRemove={setRemoving} />
      ))}
      {removing !== null ? <RemoveDialog removal={removing} onClose={() => setRemoving(null)} onSaid={(said) => { setRemoving(null); onSaid(said); }} /> : null}
    </>
  );
}

/** An id as a list holds it, `SOURCE:HANDLE#ACCOUNT`: the name, and the account that it is fixed to. */
function idOf(id: string): { name: string; account?: string } {
  const [name = id, account] = id.split("#");
  return { name, ...(account !== undefined ? { account } : {}) };
}

/** One list: the box's (its empty state says nobody can start a run), or a project's own (it replaces the box's there). */
function PeopleList({ list, file, add, onRemove }: { list: OpPeopleListEntry; file: string; add: (start?: Start) => ReactNode; onRemove: (removal: Removal) => void }) {
  const box = list.project === undefined;
  const label = box ? "The box's list" : `The project ${list.project}`;
  const action = add(box ? {} : { project: list.project });
  const status = list.deployed ? null : <StatusBadge tone="warn">not applied yet</StatusBadge>;
  return (
    <Section
      icon={KIND_ICONS.person}
      title={label}
      description={
        box
          ? "The people who can start and steer runs with /abox. A project with its own list uses that list instead."
          : "This list replaces the box's list for the project's repositories."
      }
      actions={
        <>
          {status}
          {list.people.length > 0 ? action : null}
        </>
      }
      footer={
        <>
          Stored in <Code>{file}</Code>. A change shows its plan first. Then the box applies it.
        </>
      }
    >
      {list.people.length === 0 ? (
        <EmptyState icon={KIND_ICONS.person} title={box ? "The people list is empty" : "This list is empty"} action={action}>
          {box ? (
            <>
              Nobody can start a run. Add a person here, or run <Code>sudo abox people add NAME github:LOGIN</Code> on the box.
            </>
          ) : (
            "Nobody can start a run in this project."
          )}
        </EmptyState>
      ) : (
        <List label={label}>
          {list.people.map((person) => (
            <Row
              key={person.name}
              icon={KIND_ICONS.person}
              title={person.name}
              meta={
                <span>
                  {person.ids.map(idOf).map(({ name, account }) => (
                    <span key={name} className="mr-3">
                      <Code>{name}</Code> {account !== undefined ? `account ${account}` : "no account number"}
                    </span>
                  ))}
                </span>
              }
              actions={
                <Menu
                  label={`More for ${person.name}`}
                  items={[
                    ...(person.ids.length > 1 ? person.ids.map((id) => idOf(id).name).map((id) => ({ label: `Remove ${id}`, icon: Trash2, onSelect: () => onRemove({ person, id, project: list.project }) })) : []),
                    { label: "Remove person", icon: Trash2, danger: true, onSelect: () => onRemove({ person, project: list.project }) },
                  ]}
                />
              }
            />
          ))}
        </List>
      )}
    </Section>
  );
}

/** `people.remove`: a person by name, or one id (the person stays with the others). */
function RemoveDialog({ removal, onClose, onSaid }: { removal: Removal; onClose: () => void; onSaid: (said: Said) => void }) {
  const { person, id, project } = removal;
  const where = listName(project);
  const args = { ...(id !== undefined ? { id } : { name: person.name }), ...(project !== undefined ? { project } : {}) };
  return (
    <PlannedDialog
      title={id !== undefined ? `Remove ${id} from ${person.name}?` : `Remove ${person.name} from ${where}?`}
      op="people.remove"
      args={args}
      apply="Remove"
      variant="danger"
      onClose={onClose}
      onApplied={(result) => onSaid(appliedText(result, id !== undefined ? `${id} is removed from ${person.name}` : `${person.name} is removed from ${where}`))}
    >
      <p>{id !== undefined ? `${person.name} stays on ${where} with the other ids.` : `${person.name} can no longer start runs where ${where} applies.`}</p>
    </PlannedDialog>
  );
}

/** The code host's name for a deleted account, or for an editor it cannot name: the box never lists it. */
const isGhost = (person: string): boolean => person.toLowerCase() === "github:ghost";

/** agentd's recent refusals (status.json's `refusals`, newest first): each but a ghost's with an Add that fills the dialog. */
function Refusals({ onAdd }: { onAdd: (refusal: RefusalView) => void }) {
  const health = useQuery({ queryKey: ["health"], queryFn: api.health, staleTime: 30_000 });
  const refusals = health.data?.refusals ?? [];
  return (
    <Section
      icon={KIND_ICONS.refusal}
      title="Recent refusals"
      description="People who typed /abox but are not on a people list. Each one got a reply that says so. Add a person to let them start runs."
    >
      {health.data === undefined ? (
        health.isPending ? <Loading /> : <LoadFailed title="Could not read the refusals" error={health.error} />
      ) : refusals.length === 0 ? (
        <p className="text-meta text-muted-foreground">Nobody was refused recently.</p>
      ) : (
        <List label="Recent refusals">
          {refusals.map((refusal) => (
            <Row
              key={`${refusal.at} ${refusal.person} ${refusal.thread}`}
              icon={KIND_ICONS.refusal}
              title={
                <>
                  {refusal.name !== "" ? `${refusal.name} ` : ""}
                  <Code>{refusal.person}</Code>
                </>
              }
              meta={
                <span className="flex flex-wrap gap-x-4 gap-y-1">
                  <span>{absoluteTime(refusal.at)}</span>
                  {refusal.repo !== undefined ? <Code>{refusal.repo}</Code> : null}
                  <span>{refusal.thread}</span>
                </span>
              }
              actions={
                // a ghost is never listed, so its refusal has no Add
                isGhost(refusal.person) ? undefined : (
                  <Button variant="outline" size="xs" onClick={() => onAdd(refusal)}>
                    <UserPlus aria-hidden="true" />
                    Add
                  </Button>
                )
              }
            />
          ))}
        </List>
      )}
    </Section>
  );
}
