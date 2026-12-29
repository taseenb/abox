import { ChevronDown, ChevronUp, FolderInput, Pencil, Plus, Trash2 } from "lucide-react";
import { useId, useState, type FormEvent, type ReactNode } from "react";

import type { OpRepo, OpRepos, OpRepoSetFields } from "@api/types";

import { ConfigFrame, SaidNotice, type Said } from "@/components/config/frame";
import { FreshFirst } from "@/components/config/fresh";
import { HarnessField } from "@/components/config/harness-field";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { MemberRemoveDialog, MoveDialog } from "@/components/config/repo-project";
import { RepoWizard } from "@/components/config/repo-wizard";
import { ValuesPanel } from "@/components/config/values";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect, Textarea, TextInput } from "@/components/ui/fields";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { Menu } from "@/components/ui/overlay";
import { StatusBadge } from "@/components/ui/status";
import { linesOf, useRepos } from "@/lib/config";
import { formatInt, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useTitle } from "@/lib/title";

export function ConfigReposPage() {
  useTitle("Repositories");
  const query = useRepos();
  const [said, setSaid] = useState<Said | null>(null);
  const [adding, setAdding] = useState(false);
  const add = adding ? undefined : (
    <Button variant="outline" size="xs" onClick={() => setAdding(true)}>
      <Plus aria-hidden="true" />
      Add a repository
    </Button>
  );
  return (
    <ConfigFrame current="/config/repos">
      <SaidNotice said={said} />
      {adding ? <RepoWizard onClose={() => setAdding(false)} onSaid={setSaid} /> : null}
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <>
            <LoadFailed title="Could not list the repositories" error={query.error} />
            {add}
          </>
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <Repos view={query.data} onSaid={setSaid} actions={add} />
        </>
      )}
    </ConfigFrame>
  );
}

export function Repos({ view, onSaid, actions }: { view: OpRepos; onSaid: (said: Said) => void; actions?: ReactNode }) {
  const [editing, setEditing] = useState<OpRepo | null>(null);
  const [removing, setRemoving] = useState<OpRepo | null>(null);
  const [moving, setMoving] = useState<OpRepo | null>(null);
  const done = (said: Said) => {
    setMoving(null);
    onSaid(said);
  };
  return (
    <Section
      icon={KIND_ICONS.repository}
      title="Repositories"
      description="The repositories that runs and your own sessions work on, with the values that both see, and the commands that runs use to set up and test."
      actions={actions}
      footer={
        <>
          Stored in <Code>{view.file}</Code>. A change shows its plan first. Then the box applies it, and agentd clones a new repository.
        </>
      }
    >
      {view.repos.length === 0 ? (
        <EmptyState icon={KIND_ICONS.repository} title="No repository yet">
          Add one. Then start runs from its issues, or open your own session in it.
        </EmptyState>
      ) : (
        <List label="Repositories">
          {view.repos.map((repo) => (
            <RepoRow key={repo.slug} repo={repo} onEdit={() => setEditing(repo)} onMove={() => setMoving(repo)} onRemove={() => setRemoving(repo)} />
          ))}
        </List>
      )}
      {editing !== null ? (
        <FreshFirst onClose={() => setEditing(null)}>
          <EditDialog
            repo={editing}
            onClose={() => setEditing(null)}
            onSaid={(said) => {
              setEditing(null);
              onSaid(said);
            }}
          />
        </FreshFirst>
      ) : null}
      {moving !== null ? <MoveDialog repo={moving} onClose={() => setMoving(null)} onSaid={done} /> : null}
      {removing?.project !== undefined ? (
        <MemberRemoveDialog repo={removing} project={removing.project} onClose={() => setRemoving(null)} />
      ) : removing !== null ? (
        <PlannedDialog
          title={`Remove ${removing.slug}?`}
          op="repos.remove"
          args={{ slug: removing.slug }}
          apply="Remove"
          variant="danger"
          onClose={() => setRemoving(null)}
          onApplied={(result) => {
            setRemoving(null);
            onSaid(appliedText(result, `${removing.slug} is removed. Its values stay until you remove them`));
          }}
        >
          <p>The box stops working on it. Its clone and its values stay on the box.</p>
        </PlannedDialog>
      ) : null}
    </Section>
  );
}

const Commands = ({ lines }: { lines: string[] | undefined }) =>
  (lines ?? []).length > 0 ? (
    <>
      {(lines ?? []).map((line) => (
        <Code key={line} className="mr-1">
          {line}
        </Code>
      ))}
    </>
  ) : (
    <>none</>
  );

/** Its runs' state (enabled or disabled) in the status column, "not applied yet" in the value column while the box
 * does not run it; its visibility, base branch, commands and limits under its name (a member's are its project's). */
function RepoRow({ repo, onEdit, onMove, onRemove }: { repo: OpRepo; onEdit: () => void; onMove: () => void; onRemove: () => void }) {
  const [values, setValues] = useState(false);
  const e = repo.entry;
  return (
    <Row
      icon={KIND_ICONS.repository}
      title={<span className="font-mono">{repo.slug}</span>}
      meta={
        <span className="flex flex-wrap gap-x-4 gap-y-1">
          {repo.visibility !== undefined ? <span>{repo.visibility}</span> : null}
          {repo.project !== undefined ? (
            <span>
              project <Code>{repo.project}</Code>
            </span>
          ) : null}
          <span>base {e.base !== undefined ? <Code>{e.base}</Code> : "the default branch"}</span>
          <span>
            setup <Commands lines={e.setup} />
          </span>
          <span>
            test <Commands lines={e.test} />
          </span>
          {repo.project !== undefined ? <span>limits: the project&apos;s ({repo.project})</span> : null}
          {repo.project === undefined && e.timeout_min !== undefined ? <span>timeout {plural(e.timeout_min, "minute")}</span> : null}
          {repo.project === undefined && e.max_parallel_runs !== undefined ? <span>parallel runs {e.max_parallel_runs}</span> : null}
          {e.harness !== undefined ? (
            <span>
              harness <Code>{e.harness}</Code>
            </span>
          ) : null}
          {e.new_thread_hint !== undefined ? <span>hint on new issues {onOff(e.new_thread_hint)}</span> : null}
          {e.plan_first !== undefined ? <span>plan first {onOff(e.plan_first)}</span> : null}
          {e.keep_plan !== undefined ? <span>keep the plan {onOff(e.keep_plan)}</span> : null}
          {e.plan_folder !== undefined ? (
            <span>
              plan folder <Code>{e.plan_folder}</Code>
            </span>
          ) : null}
          {e.handoff_tokens !== undefined ? <span>hand off at {plural(e.handoff_tokens, "token")}</span> : null}
        </span>
      }
      status={e.enabled === false ? <StatusBadge tone="paused">disabled</StatusBadge> : <StatusBadge tone="ok">enabled</StatusBadge>}
      value={repo.deployed ? undefined : <StatusBadge tone="warn">not applied yet</StatusBadge>}
      actions={
        <>
          <Button variant="outline" size="xs" onClick={onEdit}>
            <Pencil aria-hidden="true" />
            Edit
          </Button>
          <Button variant="outline" size="xs" aria-expanded={values} onClick={() => setValues(!values)}>
            {values ? <ChevronUp aria-hidden="true" /> : <ChevronDown aria-hidden="true" />}
            Values ({repo.values})
          </Button>
          <Menu label={`More for ${repo.slug}`} items={[
              { label: "Move to a project…", icon: FolderInput, onSelect: onMove },
              { label: "Remove", icon: Trash2, danger: true, onSelect: onRemove },
            ]} />
        </>
      }
    >
      {values ? <ValuesPanel repo={repo.slug} /> : undefined}
    </Row>
  );
}

const onOff = (on: boolean) => (on ? "on" : "off");

/** A toggle's select: "" (agentd's default), "true" or "false". */
const toggleOf = (value: boolean | undefined) => (value === undefined ? "" : String(value));

/** agentd's rules (runner/src/config-plan.ts isPlanFolder, config-limits.ts's handoff range), checked before the plan. */
const PLAN_SEGMENT = /^[A-Za-z0-9._-]+$/;
const isPlanFolder = (value: string) =>
  value !== "" && value.length <= 100 && value.split("/").every((seg) => PLAN_SEGMENT.test(seg) && seg !== "." && seg !== ".." && seg.toLowerCase() !== ".git");
const MIN_HANDOFF = 20_000;
const MAX_HANDOFF = 2_000_000;

export interface RepoForm {
  base: string;
  setup: string;
  test: string;
  enabled: string;
  timeout: string;
  parallel: string;
  harness?: string;
  /** "", "true" or "false" ("": the key removed, agentd's default). */
  hint: string;
  planFirst: string;
  keepPlan: string;
  /** Empty: the key removed (agentd's default). */
  planFolder: string;
  handoff: string;
}

/** What `repos.set` changes: only the fields that differ from the entry (a harness of "": none of its own; an emptied
 * key of agentd's: null, back to its default). */
export function fieldsOf(entry: OpRepo["entry"], form: RepoForm): { fields: OpRepoSetFields; problems: string[] } {
  const fields: OpRepoSetFields = {};
  const problems: string[] = [];
  const same = (a: string[], b: string[]) => a.length === b.length && a.every((line, i) => line === b[i]);
  const base = form.base.trim();
  if (base !== (entry.base ?? "")) {
    if (base === "") problems.push("The base branch cannot be empty here. To remove it, edit the configuration file.");
    else fields["base"] = base;
  }
  if (!same(linesOf(form.setup), entry.setup ?? [])) fields["setup"] = linesOf(form.setup);
  if (!same(linesOf(form.test), entry.test ?? [])) fields["test"] = linesOf(form.test);
  const enabled = form.enabled === "true";
  if (enabled !== (entry.enabled !== false)) fields["enabled"] = enabled;
  const timeout = form.timeout.trim();
  if (timeout !== (entry.timeout_min === undefined ? "" : String(entry.timeout_min))) {
    const n = Number(timeout);
    if (timeout === "" || !Number.isInteger(n) || n < 1) problems.push("The timeout must be a whole number of minutes, greater than 0.");
    else fields["timeout_min"] = n;
  }
  const parallel = form.parallel.trim();
  if (parallel !== (entry.max_parallel_runs === undefined ? "" : String(entry.max_parallel_runs))) {
    const n = Number(parallel);
    if (parallel === "") fields["max_parallel_runs"] = null;
    else if (!Number.isInteger(n) || n < 1) problems.push("Parallel runs must be a whole number of 1 or more, or empty for one run at a time.");
    else fields["max_parallel_runs"] = n;
  }
  if (form.harness !== undefined && form.harness !== (entry.harness ?? "")) fields["harness"] = form.harness;
  for (const [key, value] of [
    ["new_thread_hint", form.hint],
    ["plan_first", form.planFirst],
    ["keep_plan", form.keepPlan],
  ] as const) {
    if (value !== toggleOf(entry[key])) fields[key] = value === "" ? null : value === "true";
  }
  const folder = form.planFolder.trim();
  if (folder !== (entry.plan_folder ?? "")) {
    if (folder === "") fields["plan_folder"] = null;
    else if (!isPlanFolder(folder)) problems.push("The plan folder must be a relative folder such as plans: letters, digits, '.', '_' and '-' between slashes, at most 100 characters, no '..' and no .git.");
    else fields["plan_folder"] = folder;
  }
  const handoff = form.handoff.replace(/[\s,_]/g, "");
  if (handoff !== (entry.handoff_tokens === undefined ? "" : String(entry.handoff_tokens))) {
    const n = Number(handoff);
    if (handoff === "") fields["handoff_tokens"] = null;
    else if (!/^\d+$/.test(handoff) || n < MIN_HANDOFF || n > MAX_HANDOFF) problems.push("The handoff must be a whole number of tokens from 20,000 to 2,000,000, or empty to use the default.");
    else fields["handoff_tokens"] = n;
  }
  return { fields, problems };
}

function EditDialog({ repo, onClose, onSaid }: { repo: OpRepo; onClose: () => void; onSaid: (said: Said) => void }) {
  const e = repo.entry;
  const [form, setForm] = useState<RepoForm & { harness: string }>({
    base: e.base ?? "",
    setup: (e.setup ?? []).join("\n"),
    test: (e.test ?? []).join("\n"),
    enabled: e.enabled === false ? "false" : "true",
    timeout: e.timeout_min === undefined ? "" : String(e.timeout_min),
    parallel: e.max_parallel_runs === undefined ? "" : String(e.max_parallel_runs),
    harness: e.harness ?? "",
    hint: toggleOf(e.new_thread_hint),
    planFirst: toggleOf(e.plan_first),
    keepPlan: toggleOf(e.keep_plan),
    planFolder: e.plan_folder ?? "",
    handoff: e.handoff_tokens === undefined ? "" : formatInt(e.handoff_tokens),
  });
  const [planning, setPlanning] = useState<OpRepoSetFields | null>(null);
  const id = useId();
  const { fields, problems } = fieldsOf(e, form);
  const changed = Object.keys(fields).length > 0;
  const set = (key: keyof typeof form) => (event: { target: { value: string } }) => setForm({ ...form, [key]: event.target.value });
  if (planning !== null) {
    return (
      <PlannedDialog
        title={`Change ${repo.slug}?`}
        op="repos.set"
        args={{ slug: repo.slug, fields: planning }}
        onClose={() => setPlanning(null)}
        onApplied={(result) => onSaid(appliedText(result, `${repo.slug} is changed`))}
      >
        <p>Changes {Object.keys(planning).join(", ")}.</p>
      </PlannedDialog>
    );
  }
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (changed && problems.length === 0) setPlanning(fields);
  };
  return (
    <Dialog
      wide
      title={`Edit ${repo.slug}`}
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}form`} disabled={!changed || problems.length > 0}>
            Plan
          </Button>
        </>
      }
    >
      <form id={`${id}form`} onSubmit={onSubmit} className="grid gap-3 sm:grid-cols-2" autoComplete="off">
        <Field label="Base branch" htmlFor={`${id}base`}>
          <TextInput id={`${id}base`} value={form.base} onChange={set("base")} spellCheck={false} autoCapitalize="off" data-autofocus />
        </Field>
        <Field label="Runs" htmlFor={`${id}enabled`}>
          <NativeSelect id={`${id}enabled`} value={form.enabled} onChange={set("enabled")}>
            <option value="true">enabled</option>
            <option value="false">disabled</option>
          </NativeSelect>
        </Field>
        <Field label="Setup commands (one per line)" htmlFor={`${id}setup`} className="sm:col-span-2">
          <Textarea mono id={`${id}setup`} value={form.setup} onChange={set("setup")} rows={3} spellCheck={false} />
        </Field>
        <Field label="Test commands (one per line)" htmlFor={`${id}test`} className="sm:col-span-2">
          <Textarea mono id={`${id}test`} value={form.test} onChange={set("test")} rows={3} spellCheck={false} />
        </Field>
        <Field label="Timeout (minutes)" htmlFor={`${id}timeout`}>
          <TextInput id={`${id}timeout`} value={form.timeout} onChange={set("timeout")} inputMode="numeric" placeholder="the box's default" />
        </Field>
        <Field label="Parallel runs (1 to 4)" htmlFor={`${id}parallel`}>
          <TextInput id={`${id}parallel`} value={form.parallel} onChange={set("parallel")} inputMode="numeric" placeholder="default (1)" />
        </Field>
        <HarnessField id={`${id}harness`} value={form.harness} onChange={(harness) => setForm({ ...form, harness })} fallback="Its project's, or none of its own" />
        <ToggleField id={`${id}hint`} label="Hint on new issues" value={form.hint} onChange={set("hint")} fallback />
        <ToggleField
          id={`${id}planfirst`}
          label="Plan first"
          value={form.planFirst}
          onChange={set("planFirst")}
          fallback={false}
          note={repo.project !== undefined ? PROJECT_WINS : undefined}
        />
        <ToggleField id={`${id}keepplan`} label="Keep the plan" value={form.keepPlan} onChange={set("keepPlan")} fallback />
        <Field label="Plan folder" htmlFor={`${id}planfolder`}>
          <TextInput id={`${id}planfolder`} value={form.planFolder} onChange={set("planFolder")} spellCheck={false} autoCapitalize="off" placeholder="default (plans)" />
        </Field>
        <Field label="Hand off at (tokens)" htmlFor={`${id}handoff`}>
          <TextInput
            id={`${id}handoff`}
            value={form.handoff}
            onChange={set("handoff")}
            inputMode="numeric"
            placeholder="default (300,000)"
            aria-describedby={repo.project !== undefined ? `${id}handoffnote` : undefined}
          />
          {repo.project !== undefined ? (
            <span id={`${id}handoffnote`} className="text-label text-muted-foreground">
              {PROJECT_WINS}
            </span>
          ) : null}
        </Field>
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

const PROJECT_WINS = "Its project's value wins on the project's tasks, when it has one.";

/** A key of agentd's that is on, off, or not set (its default, `fallback`). */
function ToggleField({
  id,
  label,
  value,
  onChange,
  fallback,
  note,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (event: { target: { value: string } }) => void;
  fallback: boolean;
  note?: string;
}) {
  return (
    <Field label={label} htmlFor={id}>
      <NativeSelect id={id} value={value} onChange={onChange} aria-describedby={note !== undefined ? `${id}note` : undefined}>
        <option value="">default ({onOff(fallback)})</option>
        <option value="true">on</option>
        <option value="false">off</option>
      </NativeSelect>
      {note !== undefined ? (
        <span id={`${id}note`} className="text-label text-muted-foreground">
          {note}
        </span>
      ) : null}
    </Field>
  );
}
