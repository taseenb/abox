import { useId, useState, type FormEvent } from "react";

import type { OpProject, OpRepo } from "@api/types";

import { FreshFirst } from "@/components/config/fresh";
import type { Said } from "@/components/config/frame";
import { ProjectDialog } from "@/components/config/project-dialog";
import { Loading, LoadFailed } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect } from "@/components/ui/fields";
import { useProjects } from "@/lib/config";
import { Link } from "@/lib/router";

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

/** "Move to a project…" on the Repositories tab: the project to move it to, then that project's dialog with it ticked
 * (the apply moves it out of its project, if it is in one). */
export function MoveDialog({ repo, onClose, onSaid }: { repo: OpRepo; onClose: () => void; onSaid: (said: Said) => void }) {
  const projects = useProjects();
  const [name, setName] = useState("");
  const [chosen, setChosen] = useState<OpProject | null>(null);
  const id = useId();
  const others = (projects.data?.projects ?? []).filter((project) => repo.project === undefined || !same(project.name, repo.project));
  if (chosen !== null) {
    return (
      <FreshFirst onClose={onClose}>
        <ProjectDialog project={chosen} tick={repo.slug} onClose={onClose} onSaid={onSaid} />
      </FreshFirst>
    );
  }
  const pick = others.find((project) => project.name === name) ?? others[0];
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (pick !== undefined) setChosen(pick);
  };
  return (
    <Dialog
      title={`Move ${repo.slug} to a project`}
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}form`} disabled={pick === undefined}>
            Next
          </Button>
        </>
      }
    >
      {projects.data === undefined ? (
        projects.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the projects" error={projects.error} />
        )
      ) : others.length === 0 ? (
        <p>
          There is no {repo.project === undefined ? "project" : "other project"} to move it to. Add one on the <Link to="/config/projects" className="underline">Projects</Link> tab.
        </p>
      ) : (
        <form id={`${id}form`} onSubmit={onSubmit} autoComplete="off">
          {repo.project !== undefined ? <p className="mb-3">It is in the project {repo.project} now. Choosing another project moves it there.</p> : null}
          <Field label="Project" htmlFor={`${id}project`}>
            <NativeSelect id={`${id}project`} value={pick?.name ?? ""} onChange={(event) => setName(event.target.value)} data-autofocus>
              {others.map((project) => (
                <option key={project.name} value={project.name}>
                  {project.name}
                </option>
              ))}
            </NativeSelect>
          </Field>
        </form>
      )}
    </Dialog>
  );
}

/** Remove on a member: the web's own step, not the box's refusal in the CLI's words. */
export function MemberRemoveDialog({ repo, project, onClose }: { repo: OpRepo; project: string; onClose: () => void }) {
  return (
    <Dialog
      title={`Remove ${repo.slug}?`}
      onClose={onClose}
      actions={
        <Button variant="ghost" onClick={onClose}>
          Close
        </Button>
      }
    >
      <p>
        {repo.slug} is in the project {project}. Remove it from the project {project} on the{" "}
        <Link to="/config/projects" className="underline">
          Projects
        </Link>{" "}
        tab first.
      </p>
    </Dialog>
  );
}
