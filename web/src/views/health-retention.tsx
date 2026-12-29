import { useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";

import type { HealthView, MetaView } from "@api/types";

import { appliedText, PlannedDialog } from "@/components/config/plan";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code, PathList } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/fields";
import { Section } from "@/components/ui/layout";
import { Description, DescriptionList } from "@/components/ui/list";
import { formatBytes, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";

/** null is not known (no readable configuration), 0 is off. */
const daysText = (days: number | null) => (days === null ? "—" : days === 0 ? "forever" : plural(days, "day"));
const capText = (mb: number | null) => (mb === null ? "—" : mb === 0 ? "no cap" : `${mb} MB`);

/** agentd prunes once a day, and not on standby. */
export function RetentionPanel({ trails, retention, paused }: { trails: HealthView["trails"]; retention: MetaView["retention"] | undefined; paused: boolean }) {
  const [editing, setEditing] = useState(false);
  const [said, setSaid] = useState<{ variant: "info" | "warning"; text: string } | null>(null);
  return (
    <Section
      icon={KIND_ICONS.retention}
      title="Retention"
      footer="agentd prunes the trails once a day, oldest first. A run's diff is deleted with its trail."
      actions={
        <Button
          variant="outline"
          size="xs"
          disabled={retention === undefined}
          onClick={() => {
            setSaid(null);
            setEditing(true);
          }}
        >
          Change
        </Button>
      }
    >
      <DescriptionList label="Retention">
        <Description label="Kept for">{retention !== undefined ? daysText(retention.trail_retention_days) : "—"}</Description>
        <Description label="Size cap">{retention !== undefined ? capText(retention.trail_max_mb) : "—"}</Description>
        <Description label="Trails">
          {plural(trails.files, "run")}, {formatBytes(trails.bytes)}
        </Description>
        <Description label="Oldest">{trails.oldest !== null ? <Time value={trails.oldest} /> : "—"}</Description>
      </DescriptionList>
      {paused ? <Alert variant="warning">The box is on standby. A box on standby does not prune its trails.</Alert> : null}
      {said !== null ? <Alert variant={said.variant}>{said.text}</Alert> : null}
      {editing && retention !== undefined ? <RetentionDialog retention={retention} onClose={() => setEditing(false)} onSaid={setSaid} /> : null}
    </Section>
  );
}

const RETENTION_KEYS = ["trail_retention_days", "trail_max_mb"] as const;
type RetentionKey = (typeof RETENTION_KEYS)[number];
const LABELS: Record<RetentionKey, { label: string; note: string }> = {
  trail_retention_days: { label: "Keep trails for (days)", note: "A whole number. 0 keeps the trails forever." },
  trail_max_mb: { label: "Size cap (MB)", note: "Past the cap, the oldest trails are deleted first. 0 means no cap." },
};

export function parseRetention(text: string): { value: number } | { problem: string } {
  const t = text.trim();
  if (!/^[0-9]{1,9}$/.test(t)) return { problem: "a whole number of 0 or more" };
  return { value: Number(t) };
}

function RetentionDialog({ retention, onClose, onSaid }: { retention: MetaView["retention"]; onClose: () => void; onSaid: (said: { variant: "info" | "warning"; text: string }) => void }) {
  const client = useQueryClient();
  const formId = useId();
  const initial = Object.fromEntries(RETENTION_KEYS.map((key) => [key, retention[key] === null ? "" : String(retention[key])])) as Record<RetentionKey, string>;
  const [draft, setDraft] = useState(initial);
  const [planning, setPlanning] = useState<Record<string, number> | null>(null);
  const problems: Partial<Record<RetentionKey, string>> = {};
  const changes: Record<string, number> = {};
  for (const key of RETENTION_KEYS) {
    if (draft[key].trim() === initial[key]) continue;
    const parsed = parseRetention(draft[key]);
    if ("problem" in parsed) problems[key] = parsed.problem;
    else changes[key] = parsed.value;
  }
  const changed = Object.keys(changes).length > 0;
  const invalid = Object.keys(problems).length > 0;
  if (planning !== null) {
    return (
      <PlannedDialog
        title="Change the trails' retention?"
        op="limits.set"
        args={{ values: planning }}
        onClose={onClose}
        onApplied={(result) => {
          void client.invalidateQueries({ queryKey: ["meta"] });
          onSaid(appliedText(result, "The retention is changed"));
          onClose();
        }}
      >
        <PathList>
          {Object.entries(planning).map(([key, value]) => (
            <li key={key}>
              {key}: {value}
            </li>
          ))}
        </PathList>
      </PlannedDialog>
    );
  }
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (changed && !invalid) setPlanning(changes);
  };
  return (
    <Dialog
      title="The trails' retention"
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={formId} disabled={!changed || invalid}>
            Plan
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={onSubmit} className="grid gap-4 sm:grid-cols-2">
        {RETENTION_KEYS.map((key, i) => {
          const id = `${formId}-${key}`;
          return (
            <Field key={key} label={LABELS[key].label} htmlFor={id}>
              <TextInput
                id={id}
                inputMode="numeric"
                value={draft[key]}
                aria-describedby={`${id}-note`}
                aria-invalid={problems[key] !== undefined}
                {...(i === 0 ? { "data-autofocus": "" } : {})}
                onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
              />
              <span id={`${id}-note`} className="text-label text-muted-foreground">
                <Code>{key}</Code>. {LABELS[key].note}
              </span>
              {problems[key] !== undefined ? <span className="text-label text-destructive">Must be {problems[key]}.</span> : null}
            </Field>
          );
        })}
      </form>
      <p className="mt-3 text-label text-muted-foreground">Nothing changes until you apply the plan. The Limits page shows every limit.</p>
    </Dialog>
  );
}
