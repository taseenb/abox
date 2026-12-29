import { Plus } from "lucide-react";
import { useId, useState, type FormEvent } from "react";

import type { OpProject, OpRepo } from "@api/types";

import { SaidNotice, type Said } from "@/components/config/frame";
import { HarnessField } from "@/components/config/harness-field";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { RepoWizard } from "@/components/config/repo-wizard";
import { Loading, LoadFailed } from "@/components/states";
import { Button } from "@/components/ui/button";
import { CheckboxGroup } from "@/components/ui/checkbox-group";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/fields";
import { useRepos } from "@/lib/config";

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

/** A number field: empty or 0 is none, else a whole number; null when it is neither. */
function numberOf(text: string): number | null {
  const t = text.trim();
  if (t === "") return 0;
  const n = Number(t);
  return Number.isInteger(n) && n >= 0 ? n : null;
}

/** The project another one holds `slug` in, when it is not `name`. */
function elsewhere(repos: OpRepo[], slug: string, name: string | undefined): string | undefined {
  const project = repos.find((repo) => same(repo.slug, slug))?.project;
  return project !== undefined && (name === undefined || !same(project, name)) ? project : undefined;
}

/** What `projects.add` or `projects.set` sends: for a new project its members and numbers; for one written, the members
 * added and removed, the numbers that differ (0 removes one) and the harness ("" none of its own), and `move` when an
 * added member is in another project (it moves here in the same apply). */
export function projectArgs(
  project: OpProject | undefined,
  form: { name: string; repos: string[]; parallel: string; timeout: string; harness?: string },
  configured: OpRepo[] = [],
): { args: Record<string, unknown> | null; problems: string[] } {
  const problems: string[] = [];
  const parallel = numberOf(form.parallel);
  const timeout = numberOf(form.timeout);
  if (parallel === null) problems.push("Parallel runs must be a whole number, or empty to use the default (1).");
  if (timeout === null) problems.push("The timeout must be a whole number of minutes, or empty to use its repositories' largest.");
  if (problems.length > 0 || parallel === null || timeout === null) return { args: null, problems };
  if (project === undefined) {
    const name = form.name.trim();
    if (name === "" || form.repos.length === 0) return { args: null, problems };
    return {
      args: { name, repos: form.repos, ...(parallel > 0 ? { max_parallel_runs: parallel } : {}), ...(timeout > 0 ? { timeout_min: timeout } : {}) },
      problems,
    };
  }
  const args: Record<string, unknown> = { name: project.name };
  const add = form.repos.filter((slug) => !project.repos.some((member) => same(member, slug)));
  const remove = project.repos.filter((member) => !form.repos.some((slug) => same(member, slug)));
  if (add.length > 0) args["add"] = add;
  if (remove.length > 0) args["remove"] = remove;
  if (parallel !== (project.max_parallel_runs ?? 0)) args["max_parallel_runs"] = parallel;
  if (timeout !== (project.timeout_min ?? 0)) args["timeout_min"] = timeout;
  if (form.harness !== undefined && form.harness !== (project.harness ?? "")) args["harness"] = form.harness;
  if (add.some((slug) => elsewhere(configured, slug, project.name) !== undefined)) args["move"] = true;
  return { args: Object.keys(args).length > 1 ? args : null, problems };
}

/** The members to choose from: the configured repositories. One in another project moves here when an edit chooses it;
 * a new project cannot take it (`projects.add` has no move), so there it is shown and not offered. */
function memberOptions(repos: OpRepo[], name: string | undefined) {
  return repos.map((repo) => {
    const other = elsewhere(repos, repo.slug, name);
    const description = other === undefined ? undefined : name === undefined ? `in the project ${other}` : `in ${other}: choosing it moves it here`;
    return { value: repo.slug, label: <span className="font-mono">{repo.slug}</span>, description, disabled: other !== undefined && name === undefined };
  });
}

/** Adds a project, or edits one written (`project`): its members from the configured repositories, its two numbers.
 * `tick` is a repository chosen already ("Move to a project…" on the Repositories tab). "Add a repository" opens the
 * Repositories tab's wizard in its place, and comes back here when it is done. */
export function ProjectDialog({ project, tick, onClose, onSaid }: { project?: OpProject; tick?: string; onClose: () => void; onSaid: (said: Said) => void }) {
  const repos = useRepos();
  const members = project?.repos ?? [];
  const [form, setForm] = useState({
    name: project?.name ?? "",
    repos: tick === undefined || members.some((slug) => same(slug, tick)) ? members : [...members, tick],
    parallel: project?.max_parallel_runs === undefined ? "" : String(project.max_parallel_runs),
    timeout: project?.timeout_min === undefined ? "" : String(project.timeout_min),
    harness: project?.harness ?? "",
  });
  const [planning, setPlanning] = useState<Record<string, unknown> | null>(null);
  const [wizard, setWizard] = useState(false);
  const [added, setAdded] = useState<Said | null>(null);
  const id = useId();
  const configured = repos.data?.repos ?? [];
  const { args, problems } = projectArgs(project, form, configured);
  const set = (key: "name" | "parallel" | "timeout") => (event: { target: { value: string } }) => setForm({ ...form, [key]: event.target.value });
  if (wizard) return <RepoWizard onClose={() => setWizard(false)} onSaid={setAdded} />;
  if (planning !== null) {
    return (
      <PlannedDialog
        title={project === undefined ? `Add the project ${String(planning["name"])}?` : `Change the project ${project.name}?`}
        op={project === undefined ? "projects.add" : "projects.set"}
        args={planning}
        onClose={() => setPlanning(null)}
        onApplied={(result) => onSaid(appliedText(result, project === undefined ? `The project ${String(planning["name"])} is added` : `The project ${project.name} is changed`))}
      />
    );
  }
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (args !== null) setPlanning(args);
  };
  // a member written with another case is checked under the configured slug
  const chosen = configured.filter((repo) => form.repos.some((slug) => same(slug, repo.slug))).map((repo) => repo.slug);
  const addRepo = (
    <Button type="button" variant="outline" size="xs" onClick={() => setWizard(true)}>
      <Plus aria-hidden="true" />
      Add a repository
    </Button>
  );
  return (
    <Dialog
      wide
      title={project === undefined ? "Add a project" : `Edit the project ${project.name}`}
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
      <SaidNotice said={added} />
      <form id={`${id}form`} onSubmit={onSubmit} className="grid gap-3 sm:grid-cols-2" autoComplete="off">
        {project === undefined ? (
          <Field label="Name (lowercase letters, digits and hyphens)" htmlFor={`${id}name`} className="sm:col-span-2">
            <TextInput id={`${id}name`} value={form.name} onChange={set("name")} spellCheck={false} autoCapitalize="off" data-autofocus />
          </Field>
        ) : null}
        <div className="space-y-2 sm:col-span-2">
          {repos.data === undefined ? (
            repos.isPending ? (
              <Loading />
            ) : (
              <LoadFailed title="Could not list the repositories" error={repos.error} />
            )
          ) : configured.length === 0 ? (
            <p className="text-meta text-muted-foreground">No repository is configured yet. Add one first.</p>
          ) : (
            <CheckboxGroup label="Repositories" options={memberOptions(configured, project?.name)} value={chosen} onChange={(value) => setForm({ ...form, repos: value })} />
          )}
          {repos.data !== undefined ? addRepo : null}
        </div>
        <Field label="Parallel runs (1 to 4)" htmlFor={`${id}parallel`}>
          <TextInput id={`${id}parallel`} value={form.parallel} onChange={set("parallel")} inputMode="numeric" placeholder="default (1)" />
        </Field>
        <Field label="Timeout (minutes)" htmlFor={`${id}timeout`}>
          <TextInput id={`${id}timeout`} value={form.timeout} onChange={set("timeout")} inputMode="numeric" placeholder="its repositories' largest" />
        </Field>
        {project !== undefined ? <HarnessField id={`${id}harness`} value={form.harness} onChange={(harness) => setForm({ ...form, harness })} fallback="None of its own" /> : null}
      </form>
      {problems.length > 0 ? (
        <ul className="text-label text-destructive">
          {problems.map((problem) => (
            <li key={problem}>{problem}</li>
          ))}
        </ul>
      ) : null}
    </Dialog>
  );
}

/** Renames a project (`projects.rename`): the new name, then the plan. */
export function RenameDialog({ project, onClose, onSaid }: { project: OpProject; onClose: () => void; onSaid: (said: Said) => void }) {
  const [next, setNext] = useState("");
  const [planning, setPlanning] = useState<string | null>(null);
  const id = useId();
  const name = next.trim();
  const ready = name !== "" && !same(name, project.name);
  if (planning !== null) {
    return (
      <PlannedDialog
        title={`Rename the project ${project.name} to ${planning}?`}
        op="projects.rename"
        args={{ name: project.name, new: planning }}
        onClose={() => setPlanning(null)}
        onApplied={(result) => onSaid(appliedText(result, `The project ${project.name} is now ${planning}`))}
      >
        <p>Its threads follow it to the new name. Its past runs keep the old one.</p>
      </PlannedDialog>
    );
  }
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (ready) setPlanning(name);
  };
  return (
    <Dialog
      title={`Rename the project ${project.name}`}
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}form`} disabled={!ready}>
            Plan
          </Button>
        </>
      }
    >
      <form id={`${id}form`} onSubmit={onSubmit} autoComplete="off">
        <Field label="New name (lowercase letters, digits and hyphens)" htmlFor={`${id}name`}>
          <TextInput id={`${id}name`} value={next} onChange={(event) => setNext(event.target.value)} spellCheck={false} autoCapitalize="off" data-autofocus />
        </Field>
      </form>
    </Dialog>
  );
}
