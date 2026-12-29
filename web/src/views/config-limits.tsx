import { useId, useState, type FormEvent } from "react";

import type { OpConfigRead } from "@api/types";

import { ConfigFrame, SaidNotice, type Said } from "@/components/config/frame";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code, PathList } from "@/components/ui/code";
import { Switch } from "@/components/ui/controls";
import { Field, TextInput } from "@/components/ui/fields";
import { Grid, Section, Stack } from "@/components/ui/layout";
import { useConfigFile } from "@/lib/config";
import { KIND_ICONS, type Kind } from "@/lib/icons";
import { useTitle } from "@/lib/title";

const NOTES: Record<string, { label: string; note: string }> = {
  max_fix_loops: { label: "Review rounds", note: "After this many review rounds, the lead delivers what it has. Use a whole number. 0 turns the limit off." },
  max_cost_per_run_usd: { label: "Cost per run (USD)", note: "The most one run may cost, including its child runs. 0 turns the limit off." },
  max_cost_per_day_usd: { label: "Cost per day (USD)", note: "The most that runs may spend in one UTC day, across all repositories. 0 turns the limit off." },
  trail_retention_days: { label: "Trail retention (days)", note: "How long the box keeps a run's trail. Use a whole number. 0 keeps trails forever." },
  trail_max_mb: { label: "Trail size cap (MB)", note: "When the trails reach this size, the box deletes the oldest first. 0 turns the limit off." },
  max_parallel_runs: { label: "Parallel runs", note: 'How many runs the box allows at once. Use "auto" to size it from the box, or a whole number from 1 to 16.' },
  max_builders_per_run: { label: "Builders per run", note: "How many builders a run's lead may run at once, from 1 to 6." },
  max_sessions: { label: "Agent sessions per task", note: "The most agent sessions a task may use. A long task hands off to a fresh session when its context fills up. Use a whole number of 1 or more." },
  stall_min: { label: "Silence window (minutes)", note: "A turn with no agent activity for this long is stalled. Fractions are allowed. 0 turns the check off." },
  stall_nudge: { label: "Nudge once", note: "Interrupt a stalled turn and ask the agent once to continue; a second silent window blocks the run. Off: the first window blocks it. With the nudge, 10 minutes mean up to 20." },
  max_run_min: { label: "Whole run (minutes)", note: "The longest a run may take from its start, checked during its agents' turns and before a waiting run starts again. 0 turns the limit off." },
};

/** The limits that are true or false: a switch, not a field. */
const SWITCHES = new Set(["stall_nudge"]);

/** The limits by what they bound; a key the page does not know goes with the runs. */
const GROUPS: Array<{ title: string; icon: Kind; description: string; keys: string[] }> = [
  { title: "Runs", icon: "limit", description: "How many runs the box allows at once, and how far each run goes.", keys: ["max_parallel_runs", "max_builders_per_run", "max_fix_loops", "max_sessions"] },
  { title: "Cost", icon: "cost", description: "What the runs may spend, in US dollars. Your own sessions have no limit.", keys: ["max_cost_per_run_usd", "max_cost_per_day_usd"] },
  { title: "Stalled runs", icon: "time", description: "When abox interrupts a run whose agents went silent, and how long a run may take.", keys: ["stall_min", "stall_nudge", "max_run_min"] },
  { title: "Trails", icon: "retention", description: "How long the box keeps run trails, and how much space they take.", keys: ["trail_retention_days", "trail_max_mb"] },
];
const KNOWN = new Set(GROUPS.flatMap((group) => group.keys));

type LimitValue = number | string | boolean | null;

export function limitsOf(view: OpConfigRead): Record<string, unknown> | null {
  const doc = view.doc;
  if (doc === null || typeof doc !== "object" || Array.isArray(doc)) return null;
  const limits = (doc as Record<string, unknown>)["limits"];
  if (limits === undefined) return {};
  return limits !== null && typeof limits === "object" && !Array.isArray(limits) ? (limits as Record<string, unknown>) : null;
}

/** Empty is the default (the key removed), a number, or "auto" where allowed. */
export function parseLimit(key: string, text: string): { value: LimitValue } | { problem: string } {
  const t = text.trim();
  if (t === "") return { value: null };
  if (SWITCHES.has(key)) return t === "true" || t === "false" ? { value: t === "true" } : { problem: "true or false" };
  if (key === "max_parallel_runs" && t.toLowerCase() === "auto") return { value: "auto" };
  const n = Number(t);
  if (!Number.isFinite(n)) return { problem: key === "max_parallel_runs" ? 'a number, or "auto"' : "a number" };
  return { value: n };
}

const shown = (value: unknown): string => (value === undefined ? "" : typeof value === "string" ? value : JSON.stringify(value));

export function ConfigLimitsPage() {
  useTitle("Limits");
  const query = useConfigFile();
  // kept above the form: the form is drawn again for the file's new digest once a change is applied
  const [said, setSaid] = useState<Said | null>(null);
  return (
    <ConfigFrame current="/config/limits">
      <SaidNotice said={said} />
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's configuration" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <LimitsForm key={query.data.digest} view={query.data} onSaid={setSaid} />
        </>
      )}
    </ConfigFrame>
  );
}

export function LimitsForm({ view, onSaid }: { view: OpConfigRead; onSaid: (said: Said) => void }) {
  const limits = limitsOf(view);
  const initial = Object.fromEntries(view.limit_defaults.map(({ key }) => [key, shown(limits?.[key])]));
  const [draft, setDraft] = useState<Record<string, string>>(initial);
  const [planning, setPlanning] = useState<Record<string, LimitValue> | null>(null);
  const formId = useId();
  if (limits === null) {
    return (
      <Alert variant="warning" title="The limits cannot be read">
        The configuration file is not a JSON object with a <Code>limits</Code> object. Fix it in the Editor.
      </Alert>
    );
  }
  const problems: Record<string, string> = {};
  const changes: Record<string, LimitValue> = {};
  for (const { key } of view.limit_defaults) {
    const text = draft[key] ?? "";
    if (text.trim() === (initial[key] ?? "")) continue;
    const parsed = parseLimit(key, text);
    if ("problem" in parsed) problems[key] = parsed.problem;
    else changes[key] = parsed.value;
  }
  const changed = Object.keys(changes).length > 0;
  const invalid = Object.keys(problems).length > 0;
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (changed && !invalid) setPlanning(changes);
  };
  const field = (key: string, fallback: unknown) => {
    const id = `${formId}-${key}`;
    const set = limits[key] !== undefined;
    if (SWITCHES.has(key)) {
      const on = (draft[key] ?? "") === "" ? fallback === true : draft[key] === "true";
      // back to the default's value on an unset key: unset again, so a toggle there and back changes nothing
      const toggle = (next: boolean) => setDraft({ ...draft, [key]: initial[key] === "" && next === fallback ? "" : String(next) });
      return (
        <Field key={key} label={NOTES[key]?.label ?? key} htmlFor={id}>
          <Switch id={id} describedBy={`${id}-note`} checked={on} onChange={toggle} label={NOTES[key]?.label ?? key} hideLabel />
          <span id={`${id}-note`} className="text-label text-muted-foreground">
            <Code>{key}</Code> {set ? "is set" : `uses the default (${String(fallback)})`}. {NOTES[key]?.note ?? ""}
          </span>
        </Field>
      );
    }
    return (
      <Field key={key} label={NOTES[key]?.label ?? key} htmlFor={id}>
        <TextInput
          id={id}
          inputMode={key === "max_parallel_runs" ? "text" : "decimal"}
          value={draft[key] ?? ""}
          placeholder={`default (${String(fallback)})`}
          aria-describedby={`${id}-note`}
          aria-invalid={problems[key] !== undefined}
          onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
        />
        <span id={`${id}-note`} className="text-label text-muted-foreground">
          <Code>{key}</Code> {set ? "is set" : `uses the default (${String(fallback)})`}. {NOTES[key]?.note ?? ""}
        </span>
        {problems[key] !== undefined ? <span className="text-label text-destructive">Must be {problems[key]}.</span> : null}
      </Field>
    );
  };
  return (
    <Stack gap={6}>
      <form id={formId} onSubmit={onSubmit} aria-label="Limits">
        <Stack gap={6}>
          {GROUPS.map((group) => {
            const keys = view.limit_defaults.filter(({ key }) => (group.title === "Runs" ? !KNOWN.has(key) || group.keys.includes(key) : group.keys.includes(key)));
            return keys.length > 0 ? (
              <Section key={group.title} icon={KIND_ICONS[group.icon]} title={group.title} description={group.description} boxed>
                <Grid cols={2} gap={4}>
                  {keys.map(({ key, default: fallback }) => field(key, fallback))}
                </Grid>
              </Section>
            ) : null;
          })}
        </Stack>
      </form>
      <div className="flex flex-wrap items-center justify-end gap-2">
        <p className="mr-auto text-label text-muted-foreground">An empty field uses the default. Saving shows the plan first. Nothing changes until you apply it.</p>
        <Button variant="ghost" disabled={!changed && !invalid} onClick={() => setDraft(initial)}>
          Reset
        </Button>
        <Button type="submit" form={formId} disabled={!changed || invalid}>
          Save
        </Button>
      </div>
      {planning !== null ? (
        <PlannedDialog
          title="Change the limits?"
          op="limits.set"
          args={{ values: planning }}
          onClose={() => setPlanning(null)}
          onApplied={(result) => {
            setPlanning(null);
            onSaid(appliedText(result, "The limits are changed"));
          }}
        >
          <PathList>
            {Object.entries(planning).map(([key, value]) => (
              <li key={key}>
                {key}: {value === null ? "default" : String(value)}
              </li>
            ))}
          </PathList>
        </PlannedDialog>
      ) : null}
    </Stack>
  );
}
