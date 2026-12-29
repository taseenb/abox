import { useId, useState, type FormEvent } from "react";

import type { OpConfigApplied, OpPeopleAddPlanned } from "@api/types";

import type { Said } from "@/components/config/frame";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect, Textarea, TextInput } from "@/components/ui/fields";
import { useProjects } from "@/lib/config";

/** The list's words: the box's, or a project's own. */
export function listName(project: string | undefined): string {
  return project === undefined ? "the box's list" : `the list of the project ${project}`;
}

/** The ids typed one per line: trimmed, the empty lines left out. */
export function idsOf(text: string): string[] {
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
}

/** What `people.add` sends: the name, the ids, and the project when the list is a project's. Null until both are given. */
export function personArgs(form: { name: string; ids: string; project: string }): Record<string, unknown> | null {
  const name = form.name.trim();
  const ids = idsOf(form.ids);
  if (name === "" || ids.length === 0) return null;
  return { name, ids, ...(form.project !== "" ? { project: form.project } : {}) };
}

/**
 * Adds a person to a list (`people.add`): the name, the ids one per line, and the list (the box's, or a project's own).
 * `start` fills the form (a refusal's Add: its name and id). The plan comes first, then the apply.
 */
export function PersonDialog({ start, onClose, onSaid }: { start?: { name?: string; ids?: string[]; project?: string }; onClose: () => void; onSaid: (said: Said) => void }) {
  const projects = useProjects();
  const [form, setForm] = useState({ name: start?.name ?? "", ids: (start?.ids ?? []).join("\n"), project: start?.project ?? "" });
  const [planning, setPlanning] = useState<Record<string, unknown> | null>(null);
  const id = useId();
  const args = personArgs(form);
  if (planning !== null) {
    const name = String(planning["name"]);
    const where = listName(planning["project"] === undefined ? undefined : String(planning["project"]));
    return (
      <PlannedDialog<OpConfigApplied, OpPeopleAddPlanned>
        title={`Add ${name} to ${where}?`}
        op="people.add"
        args={planning}
        details={(planned) => (planned.note ? <Alert variant="info">{planned.note}</Alert> : null)}
        onClose={() => setPlanning(null)}
        onApplied={(result) => onSaid(appliedText(result, `${name} is added to ${where}`))}
      />
    );
  }
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (args !== null) setPlanning(args);
  };
  const names = projects.data?.projects.map((project) => project.name) ?? [];
  return (
    <Dialog
      wide
      title="Add a person"
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}form`} disabled={args === null}>
            Plan
          </Button>
        </>
      }
    >
      <form id={`${id}form`} onSubmit={onSubmit} className="grid gap-3" autoComplete="off">
        <Field label="Name" htmlFor={`${id}name`}>
          <TextInput id={`${id}name`} value={form.name} onChange={(event) => setForm({ ...form, name: event.target.value })} spellCheck={false} data-autofocus />
        </Field>
        <Field label="Ids, one per line (for example github:alice)" htmlFor={`${id}ids`}>
          <Textarea id={`${id}ids`} mono value={form.ids} onChange={(event) => setForm({ ...form, ids: event.target.value })} spellCheck={false} autoCapitalize="off" />
        </Field>
        <Field label="List" htmlFor={`${id}list`}>
          <NativeSelect id={`${id}list`} value={form.project} onChange={(event) => setForm({ ...form, project: event.target.value })}>
            <option value="">The box's list</option>
            {[...names, ...(form.project !== "" && !names.includes(form.project) ? [form.project] : [])].map((name) => (
              <option key={name} value={name}>
                The project {name}
              </option>
            ))}
          </NativeSelect>
        </Field>
      </form>
    </Dialog>
  );
}
