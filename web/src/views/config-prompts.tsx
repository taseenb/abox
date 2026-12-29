import { History, Pencil, RotateCcw } from "lucide-react";
import { useId, useState } from "react";

import type { OpConfigApplied, OpPromptBackup, OpPromptItem, OpPromptPlaceholder, OpPrompts, OpPromptState } from "@api/types";

import { ConfigFrame, SaidNotice, stampTime, type Said } from "@/components/config/frame";
import { FreshFirst } from "@/components/config/fresh";
import { appliedText, DiffLines, PlannedDialog } from "@/components/config/plan";
import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Textarea } from "@/components/ui/fields";
import { Section, Stack, ViewTabs, type ViewTab } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { usePrompt, usePromptBackups, usePrompts } from "@/lib/config";
import { formatBytes } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import type { Tone } from "@/lib/tones";
import { useTitle } from "@/lib/title";

/** The prompt operations (`cli/internal/ops/prompts.go`): a write is planned, then applied with its plan's digest; a
 * text is sent whole, never echoed back. */

const GROUPS = [
  { kind: "run", icon: KIND_ICONS.run, title: "Run templates", note: "The task that each run gives the lead. abox fills in its placeholders when the run starts." },
  { kind: "agent", icon: KIND_ICONS.agent, title: "Agents", note: "Each agent's instructions. Your text replaces the body, and abox's front matter (permissions, mode and model) stays." },
] as const;

const CHANGED: OpPromptState = "yours, default changed";
const UNKNOWN: OpPromptState = "yours, base unknown";

const sentence = (text: string): string => (text === "" ? text : `${text.charAt(0).toUpperCase()}${text.slice(1)}.`);

const STATE_TONE: Record<OpPromptState, Tone> = { default: "neutral", yours: "info", "yours, default changed": "warn", "yours, base unknown": "info" };

/** Whose the text is, as the CLI says it ("yours, default changed"). */
export const PromptStateBadge = ({ state }: { state: OpPromptState }) => <StatusBadge tone={STATE_TONE[state]}>{state}</StatusBadge>;

const NotApplied = () => <StatusBadge tone="warn">not applied</StatusBadge>;

export function ConfigPromptsPage() {
  useTitle("Prompts");
  const query = usePrompts();
  const [said, setSaid] = useState<Said | null>(null);
  const [editing, setEditing] = useState<string | null>(null);
  const ended = (text: Said) => {
    setEditing(null);
    setSaid(text);
  };
  return (
    <ConfigFrame current="/config/prompts">
      <SaidNotice said={said} />
      {editing !== null ? (
        <FreshFirst key={editing} onClose={() => setEditing(null)}>
          <PromptEditor name={editing} onClose={() => setEditing(null)} onSaid={ended} />
        </FreshFirst>
      ) : null}
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the prompts" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <PromptList view={query.data} onEdit={setEditing} />
        </>
      )}
    </ConfigFrame>
  );
}

export function PromptList({ view, onEdit }: { view: OpPrompts; onEdit: (name: string) => void }) {
  return (
    <Stack gap={6}>
      {view.problems.length > 0 ? (
        <Alert variant="danger" title="abox config sync refuses your prompts until you fix them">
          <ul>
            {view.problems.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        </Alert>
      ) : null}
      {view.warnings.length > 0 ? (
        <Alert variant="warning" title="Your prompts leave something out">
          <ul>
            {view.warnings.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        </Alert>
      ) : null}
      {GROUPS.map((group) => (
        <Section key={group.kind} icon={group.icon} title={group.title} description={group.note}>
          <List label={group.title}>
            {view.prompts
              .filter((prompt) => prompt.kind === group.kind)
              .map((prompt) => (
                <PromptRow key={prompt.name} prompt={prompt} onEdit={() => onEdit(prompt.name)} />
              ))}
          </List>
        </Section>
      ))}
      <p className="text-label text-muted-foreground">
        Your prompts are in <Code>{view.source}</Code> and are deployed to <Code>{view.deployed}</Code>. You can also edit them on the box with <Code>abox prompts</Code>.
      </p>
    </Stack>
  );
}

/** Whose its text is in the status column; "not applied" in the value column while the box runs another. */
function PromptRow({ prompt, onEdit }: { prompt: OpPromptItem; onEdit: () => void }) {
  return (
    <Row
      icon={KIND_ICONS.prompt}
      title={<span className="font-mono">{prompt.name}</span>}
      meta={sentence(prompt.description)}
      status={<PromptStateBadge state={prompt.state} />}
      value={prompt.applied ? undefined : <NotApplied />}
      actions={
        <Button variant="outline" size="xs" onClick={onEdit}>
          <Pencil aria-hidden="true" />
          Edit
        </Button>
      }
    />
  );
}

type EditorTab = "yours" | "default" | "changed";

const rowsOf = (text: string) => Math.min(36, Math.max(10, text.split("\n").length + 2));

function PromptEditor({ name, onClose, onSaid }: { name: string; onClose: () => void; onSaid: (said: Said) => void }) {
  const query = usePrompt(name);
  const [draft, setDraft] = useState<string | null>(null);
  const [tab, setTab] = useState<EditorTab>("yours");
  const [doing, setDoing] = useState<"write" | "reset" | null>(null);
  const [backups, setBackups] = useState(false);
  const keep = useOp<OpConfigApplied>();
  const areaId = useId();
  const defaultId = useId();
  if (query.data === undefined) {
    return (
      <Section
        icon={KIND_ICONS.prompt}
        title={`Editing ${name}`}
        actions={
          <Button variant="ghost" size="xs" onClick={onClose}>
            Close
          </Button>
        }
        boxed
      >
        {query.isPending ? <Loading /> : <LoadFailed title={`Could not read ${name}`} error={query.error} />}
      </Section>
    );
  }
  const read = query.data;
  const shown = read.yours ?? read.default;
  const text = draft ?? shown;
  const changed = read.changed ?? [];
  const canKeep = read.state === CHANGED || read.state === UNKNOWN;
  if (keep.isError && needsFreshLogin(keep.error)) return <FreshLinkDialog detail={keep.error.message} onClose={() => keep.reset()} />;
  const tabs: Array<ViewTab<EditorTab>> = [
    { id: "yours", label: "Yours" },
    { id: "default", label: "abox's default" },
    ...(changed.length > 0 ? [{ id: "changed" as const, label: "What changed" }] : []),
  ];
  return (
    <Section
      icon={KIND_ICONS.prompt}
      title={`${read.yours !== undefined ? "Editing" : "A new override of"} ${name}`}
      description={sentence(read.description)}
      actions={<PromptStateBadge state={read.state} />}
      boxed
    >
      <Stack gap={4}>
        {read.state === CHANGED ? (
          <Alert variant="warning" title="abox's default changed since yours was written">
            The What changed tab shows how. Edit your text to follow it, or choose Keep mine. Keep mine leaves your text as it is and records abox's current default as its base.
          </Alert>
        ) : null}
        {read.state === UNKNOWN ? (
          <Alert title="The default your text was written against is not recorded">Keep mine records abox's current default as its base, so that this page shows when the default changes later.</Alert>
        ) : null}
        {read.front_matter !== undefined ? (
          <div className="space-y-1">
            <p className="text-label text-muted-foreground">abox's front matter sets the permissions, mode and model. Your text is the body under it.</p>
            <CodeBlock aria-label="abox's front matter">{read.front_matter}</CodeBlock>
          </div>
        ) : null}
        <ViewTabs label="Which text" tabs={tabs} current={tab} onSelect={setTab} />
        {tab === "yours" ? (
          <div className="grid gap-4 lg:grid-cols-4">
            <div className={read.placeholders.length > 0 ? "space-y-1 lg:col-span-3" : "space-y-1 lg:col-span-4"}>
              <label htmlFor={areaId} className="sr-only">
                {name}
              </label>
              <Textarea
                mono
                id={areaId}
                value={text}
                onChange={(event) => setDraft(event.target.value)}
                spellCheck={false}
                autoCapitalize="off"
                autoComplete="off"
                rows={rowsOf(text)}
              />
              {read.yours === undefined ? <p className="text-label text-muted-foreground">You have no override. This is abox's default. It becomes yours when you change it and apply it.</p> : null}
            </div>
            {read.placeholders.length > 0 ? <Placeholders placeholders={read.placeholders} text={text} /> : null}
          </div>
        ) : tab === "default" ? (
          <>
            <label htmlFor={defaultId} className="sr-only">
              abox's default of {name}
            </label>
            <Textarea mono id={defaultId} value={read.default} readOnly spellCheck={false} rows={rowsOf(read.default)} />
          </>
        ) : (
          <div className="space-y-1">
            <p className="text-label text-muted-foreground">The default your text was written against, compared with abox's current default.</p>
            <DiffLines lines={changed} label="What changed in abox's default" />
          </div>
        )}
        {keep.isError ? <OpFailure error={keep.error} /> : null}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
          <Button variant="outline" onClick={() => setBackups(true)} disabled={backups}>
            <History aria-hidden="true" />
            Backups
          </Button>
          {read.yours !== undefined ? (
            <Button variant="outline" onClick={() => setDoing("reset")}>
              <RotateCcw aria-hidden="true" />
              Reset to default
            </Button>
          ) : null}
          {canKeep ? (
            <Button
              variant="outline"
              disabled={keep.isPending}
              onClick={() =>
                keep.mutate({ name: "prompts.keep", args: { name } }, { onSuccess: (result) => onSaid(appliedText(result, `${name} keeps your text, now based on abox's current default`)) })
              }
            >
              {keep.isPending ? "Keeping…" : "Keep mine"}
            </Button>
          ) : null}
          <Button disabled={text === shown} onClick={() => setDoing("write")}>
            Plan and apply
          </Button>
        </div>
        {backups ? <PromptBackups name={name} onSaid={onSaid} /> : null}
        {doing === "write" ? (
          <PlannedDialog
            title={`Write ${name}?`}
            op="prompts.write"
            args={{ name, text, base: read.digest }}
            onClose={() => setDoing(null)}
            onApplied={(result) => onSaid(appliedText(result, `${name} is written`))}
          />
        ) : null}
        {doing === "reset" ? (
          <PlannedDialog
            title={`Reset ${name} to abox's default?`}
            op="prompts.reset"
            args={{ name }}
            apply="Reset"
            variant="danger"
            onClose={() => setDoing(null)}
            onApplied={(result) => onSaid(appliedText(result, `${name} is abox's default again`))}
          >
            <p>This removes your text and the default it was written against, and keeps a backup of both. The agents then get abox's default.</p>
          </PlannedDialog>
        ) : null}
      </Stack>
    </Section>
  );
}

/** Each placeholder of a run template: whether the text uses it; a required one unused is an error. */
function Placeholders({ placeholders, text }: { placeholders: OpPromptPlaceholder[]; text: string }) {
  return (
    <div className="space-y-2">
      <p className="text-label font-medium text-foreground">Placeholders</p>
      <List label="Placeholders">
        {placeholders.map((p) => {
          const used = text.includes(`{{${p.name}}}`);
          return (
            <Row
              key={p.name}
              title={<span className="font-mono text-meta">{`{{${p.name}}}`}</span>}
              meta={p.required ? "required" : undefined}
              status={<StatusBadge tone={used ? "ok" : p.required ? "error" : "neutral"}>{used ? "used" : "not used"}</StatusBadge>}
            />
          );
        })}
      </List>
      <p className="text-label text-muted-foreground">abox fills in each placeholder when the run starts. A required placeholder holds the run's task.</p>
    </div>
  );
}

function PromptBackups({ name, onSaid }: { name: string; onSaid: (said: Said) => void }) {
  const query = usePromptBackups(name, true);
  const [restoring, setRestoring] = useState<OpPromptBackup | null>(null);
  return (
    <Section level={3} icon={KIND_ICONS.backup} title="Backups" description="Each write, reset, keep and restore makes a backup.">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the backups" error={query.error} />
        )
      ) : query.data.backups.length === 0 ? (
        <EmptyState icon={KIND_ICONS.backup} title={`No backup of ${name} yet`}>
          Each write, reset, keep and restore makes one.
        </EmptyState>
      ) : (
        <List label={`Backups of ${name}`}>
          {query.data.backups.map((backup) => (
            <Row
              key={backup.stamp}
              icon={KIND_ICONS.backup}
              title={stampTime(backup.stamp)}
              meta={`${formatBytes(backup.bytes)}${backup.base ? ", with its base" : ""}`}
              actions={
                <Button variant="outline" size="xs" onClick={() => setRestoring(backup)}>
                  Restore
                </Button>
              }
            />
          ))}
        </List>
      )}
      {restoring !== null ? (
        <PlannedDialog
          title={`Restore the backup of ${stampTime(restoring.stamp)}?`}
          op="prompts.restore"
          args={{ name, stamp: restoring.stamp }}
          apply="Restore"
          onClose={() => setRestoring(null)}
          onApplied={(result) => onSaid(appliedText(result, `The backup of ${name} is restored`))}
        >
          <p>{name} becomes this backup (yours as it is now is backed up first).</p>
        </PlannedDialog>
      ) : null}
    </Section>
  );
}
