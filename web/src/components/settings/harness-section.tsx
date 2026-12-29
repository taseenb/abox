import { useState } from "react";

import type { OpHarnessShow } from "@api/types";

import { SaidNotice, type Said } from "@/components/config/frame";
import { FreshFirst } from "@/components/config/fresh";
import { appliedText, PlannedDialog } from "@/components/config/plan";
import { Loading, LoadFailed } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { List, Row } from "@/components/ui/list";
import { Section } from "@/components/ui/layout";
import { RadioGroup } from "@/components/ui/radio-group";
import { StatusBadge } from "@/components/ui/status";
import { KIND_ICONS } from "@/lib/icons";
import { useHarnesses } from "@/lib/settings";

type Harness = OpHarnessShow["harnesses"][number];

/** "Name (id)", as `abox harness default` names one; the id alone when it has no other name. */
export const harnessName = (h: Harness): string => (h.name !== "" && h.name !== h.id ? `${h.name} (${h.id})` : h.id);

/**
 * The box's harnesses, as `abox harness default` shows them: the one runs that name none use is marked; an installed one
 * can be chosen for those runs (a planned edit of the configuration, as `sudo abox harness default ID`); one not installed
 * names its ext add. Choosing another removes nothing.
 */
export function HarnessSection() {
  const query = useHarnesses();
  const [making, setMaking] = useState<Harness | null>(null);
  const [said, setSaid] = useState<Said | null>(null);
  const view = query.data;
  const current = view?.harnesses.find((h) => h.default);
  return (
    <Section
      icon={KIND_ICONS.harness}
      title="Harness"
      description={current !== undefined ? <>Runs that name no harness use {harnessName(current)}. Your own sessions use the one you open.</> : undefined}
    >
      <SaidNotice said={said} />
      {view === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's harnesses" error={query.error} />
        )
      ) : (
        <List label="The harnesses">
          {view.harnesses.map((h) => (
            <Row
              key={h.id}
              title={harnessName(h)}
              meta={
                !h.installed ? (
                  <>
                    Not installed. Run <Code>sudo abox ext add {h.id}</Code> on the box.
                  </>
                ) : h.model === undefined ? (
                  "No model, so it runs nothing. Choose its default model above."
                ) : undefined
              }
              status={h.default ? <StatusBadge tone="ok">runs that name none</StatusBadge> : undefined}
              actions={
                h.installed && !h.default ? (
                  <Button variant="outline" size="xs" aria-label={`Use for runs: ${harnessName(h)}`} onClick={() => setMaking(h)}>
                    Use for runs
                  </Button>
                ) : undefined
              }
            />
          ))}
        </List>
      )}
      {making !== null ? (
        <FreshFirst onClose={() => setMaking(null)}>
          <PlannedDialog
            title={`Use ${harnessName(making)} for runs that name no harness?`}
            op="harness.default"
            args={{ id: making.id }}
            apply="Use for runs"
            onClose={() => setMaking(null)}
            onApplied={(result) => {
              setMaking(null);
              setSaid(appliedText(result, `Runs that name no harness now use ${harnessName(making)}`));
            }}
          >
            <p>Runs that name no harness use it from now on. The other harnesses stay installed.</p>
          </PlannedDialog>
        </FreshFirst>
      ) : null}
    </Section>
  );
}

/**
 * The Models page's harness switch: with more than one harness installed, each one's models are shown and saved apart,
 * listed by name (none chosen: the harness of runs that name none). Switching waits for the changes to be saved or discarded.
 */
export function HarnessSwitch({ value, onChange, disabled }: { value: string | undefined; onChange: (id: string | undefined) => void; disabled: boolean }) {
  const installed = (useHarnesses().data?.harnesses ?? []).filter((h) => h.installed);
  if (installed.length < 2) return null;
  const byName = [...installed].sort((a, b) => harnessName(a).localeCompare(harnessName(b)));
  const def = installed.find((h) => h.default)?.id;
  return (
    <div className="space-y-1">
      <RadioGroup
        label="The models of"
        orientation="horizontal"
        disabled={disabled}
        options={byName.map((h) => ({ value: h.id, label: harnessName(h) }))}
        value={value ?? def ?? null}
        onChange={(id) => onChange(id === def ? undefined : id)}
      />
      {disabled ? <p className="text-meta text-muted-foreground">Save or discard the changes to see another harness&apos;s models.</p> : null}
    </div>
  );
}
