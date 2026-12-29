import { Eraser, Undo2 } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";

import type { OpModel, OpModels } from "@api/types";

import { DataTable, type Column, type DataTableHandle } from "@/components/data-table";
import { SettingsFrame } from "@/components/settings/frame";
import { HarnessSection, HarnessSwitch } from "@/components/settings/harness-section";
import { KeyBadge, KeyHints, RefText, Unset } from "@/components/settings/model-parts";
import { ModelSave } from "@/components/settings/model-save";
import { ModelSearch } from "@/components/settings/model-search";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Section, Stack } from "@/components/ui/layout";
import { StatusBadge } from "@/components/ui/status";
import { NO_FILTER, splitRef, type CatalogFilter } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { KIND_ICONS } from "@/lib/icons";
import { changeList, kindOf, labelOf, ROLE_NOTES, SLOTS, slotView, stage, type Changes, type Said, type Slot, type SlotView, type Staged } from "@/lib/models";
import { useModels } from "@/lib/settings";
import { useTitle } from "@/lib/title";

export function SettingsModelsPage() {
  useTitle("Model settings");
  const [harness, setHarness] = useState<string | undefined>(undefined);
  const [unsaved, setUnsaved] = useState(0);
  const query = useModels(harness);
  return (
    <SettingsFrame current="/settings/models">
      <HarnessSwitch value={harness} onChange={setHarness} disabled={unsaved > 0} />
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the box's models" error={query.error} />
        )
      ) : (
        <>
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <ModelSettings key={harness ?? ""} view={query.data} harness={harness} onUnsaved={setUnsaved} />
        </>
      )}
    </SettingsFrame>
  );
}

/**
 * The roles table first, as `abox model` opens: each row's model, variant, price and key. Choosing a row opens the
 * search beside it (below it on a narrow screen); a chosen model is staged, marked, and counted in the header until
 * Review and save writes the changes together. Leaving the page drops them.
 */
function ModelSettings({ view, harness, onUnsaved }: { view: OpModels; harness: string | undefined; onUnsaved: (count: number) => void }) {
  const [changes, setChanges] = useState<Changes>({});
  const [editing, setEditing] = useState<Slot | null>(null);
  const [cursor, setCursor] = useState<Slot>("default");
  const [filter, setFilter] = useState<CatalogFilter>(NO_FILTER);
  const [reviewing, setReviewing] = useState(false);
  const [said, setSaid] = useState<Said[]>([]);
  const roles = useRef<DataTableHandle>(null);

  const saved = (slot: Slot): OpModel | undefined => view.models.find((model) => model.kind === kindOf(slot));
  const rows = SLOTS.map((slot) => slotView(slot, saved(slot), changes[slot]));
  const unsaved = changeList(changes, saved);
  useEffect(() => onUnsaved(unsaved.length), [onUnsaved, unsaved.length]);
  const current = (slot: Slot): string | undefined => {
    const own = rows.find((row) => row.slot === slot)?.ref ?? null;
    return own ?? (slot === "default" || slot === "small" ? undefined : (rows[0]?.ref ?? undefined));
  };

  const put = (slot: Slot, now: Staged | null) => setChanges((before) => stage(before, slot, now, saved(slot)));
  const review = () => {
    setSaid([]);
    setReviewing(true);
  };
  const backToRoles = () => {
    setEditing(null);
    roles.current?.focus();
  };
  /** Back to the default (a role, the abox agent) or none (the small model); a change of a row with nothing saved is
   * dropped. */
  const clear = (slot: Slot) => {
    if (slot !== "default") put(slot, saved(slot) === undefined ? null : { ref: null });
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!(event.target instanceof HTMLTableElement) || event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key === "c" || event.key === "Delete" || event.key === "Backspace") clear(cursor);
    else if (event.key === "s" && unsaved.length > 0) review();
    else return;
    event.preventDefault();
  };

  return (
    <Stack gap={6}>
      {said.length > 0 ? (
        <Alert variant={said.some((line) => line.variant === "warning") ? "warning" : "info"}>
          {said.map((line) => (
            <p key={line.text}>{line.text}</p>
          ))}
        </Alert>
      ) : null}
      {view.has_default ? null : view.default === false ? (
        <Alert variant="warning" title={`${view.harness ?? "This harness"} has no default model`}>
          It runs nothing until it has one. Choose it below.
        </Alert>
      ) : (
        <Alert variant="danger" title="The box has no default model">
          No work starts until the box has one. Choose it below.
        </Alert>
      )}
      {view.cost_notice !== undefined ? <Alert>{view.cost_notice}</Alert> : null}

      <Section
        icon={KIND_ICONS.model}
        title={
          <>
            Models
            {view.harness !== undefined && view.harness !== "" ? <span className="ml-2 text-meta font-normal text-muted-foreground">{view.harness}</span> : null}
          </>
        }
        description="Choose each role's model, then review and save them together. A role with no model of its own uses the default."
        actions={
          <>
            <span role="status">{unsaved.length > 0 ? <StatusBadge tone="info">{`${unsaved.length} unsaved`}</StatusBadge> : null}</span>
            <Button variant="ghost" size="sm" disabled={unsaved.length === 0} onClick={() => setChanges({})}>
              <Undo2 aria-hidden="true" />
              Discard
            </Button>
            <Button size="sm" disabled={unsaved.length === 0} onClick={review}>
              Review and save
            </Button>
          </>
        }
      >
        <div className="@container">
          <div className={cn("grid items-start gap-4", editing !== null && "@5xl:grid-cols-2")}>
            <div className="@container min-w-0 space-y-2" onKeyDown={onKeyDown}>
              <DataTable
                ref={roles}
                caption="Roles"
                columns={roleColumns({ onUndo: (slot) => put(slot, null), onClear: clear })}
                rows={rows}
                rowKey={(row) => row.slot}
                count={false}
                selection={{
                  selected: editing,
                  focused: cursor,
                  onFocusChange: (slot) => setCursor(slot as Slot),
                  onSelect: (row) => {
                    setCursor(row.slot);
                    setEditing(row.slot);
                  },
                  onEscape: editing !== null ? backToRoles : undefined,
                }}
              />
              <p className="text-meta text-muted-foreground">
                <span className="font-medium text-foreground">{cursor}</span>: {ROLE_NOTES[cursor]}
              </p>
              {rows.flatMap((row) => row.notes.map((note) => ({ slot: row.slot, note }))).map(({ slot, note }) => (
                <p key={`${slot}${note}`} className={cn("text-meta", note.startsWith("warning:") ? "text-warning" : "text-muted-foreground")}>
                  {slot}: {note}
                </p>
              ))}
              <KeyHints
                hints={[
                  ["↑↓", "move"],
                  ["Enter", "choose a model"],
                  ["c", "clear"],
                  ["s", "review and save"],
                ]}
              />
            </div>
            {editing !== null ? (
              <ModelSearch
                key={editing}
                slot={editing}
                harness={harness}
                current={current(editing)}
                filter={filter}
                onFilter={setFilter}
                onStage={(now) => {
                  put(editing, now);
                  backToRoles();
                }}
                onClose={backToRoles}
              />
            ) : null}
          </div>
        </div>
      </Section>

      <HarnessSection />

      {reviewing ? (
        <ModelSave
          changes={unsaved}
          harness={harness}
          onSaved={(slot, line) => {
            setChanges((before) => stage(before, slot, null, undefined));
            setSaid((before) => [...before, line]);
          }}
          onClose={() => setReviewing(false)}
        />
      ) : null}
    </Stack>
  );
}

function roleColumns({ onUndo, onClear }: { onUndo: (slot: Slot) => void; onClear: (slot: Slot) => void }): Array<Column<SlotView>> {
  return [
    {
      id: "role",
      header: "Role",
      className: "whitespace-nowrap",
      cell: (row) => (
        <span title={ROLE_NOTES[row.slot]} className="text-foreground">
          {row.slot}
        </span>
      ),
    },
    {
      id: "model",
      header: "Model",
      cell: (row) => (
        <span className="flex items-baseline gap-2">
          {row.staged ? (
            <span className="text-info" title="Not saved yet">
              ●<span className="sr-only">unsaved:</span>
            </span>
          ) : null}
          {row.ref !== null ? <RefText text={splitRef(row.ref).model} /> : <Unset slot={row.slot} />}
        </span>
      ),
    },
    { id: "variant", header: "Variant", className: "whitespace-nowrap", cell: (row) => (row.ref !== null ? splitRef(row.ref).variant : "") },
    {
      id: "price",
      header: "$ in/out",
      align: "right",
      className: "hidden whitespace-nowrap @xl:table-cell",
      cell: (row) => (
        <span title={row.priceTitle} className={row.priced ? undefined : "text-muted-foreground"}>
          {row.price}
        </span>
      ),
    },
    { id: "key", header: "Key", className: "whitespace-nowrap", cell: (row) => (row.key !== null ? <KeyBadge state={row.key} /> : null) },
    {
      id: "actions",
      header: "",
      align: "right",
      className: "w-0 whitespace-nowrap",
      cell: (row) =>
        row.staged ? (
          <Button variant="ghost" size="xs" className="-my-1" title="Undo" aria-label={`Undo the change to ${labelOf(row.slot)}`} onClick={() => onUndo(row.slot)}>
            <Undo2 aria-hidden="true" />
            <span className="hidden @2xl:inline">Undo</span>
          </Button>
        ) : row.slot !== "default" && row.ref !== null ? (
          <Button variant="ghost" size="xs" className="-my-1" title="Clear" aria-label={`Clear ${labelOf(row.slot)}`} onClick={() => onClear(row.slot)}>
            <Eraser aria-hidden="true" />
            <span className="hidden @2xl:inline">Clear</span>
          </Button>
        ) : null,
    },
  ];
}
