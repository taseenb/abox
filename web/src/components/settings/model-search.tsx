import { ArrowLeft, X } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";

import type { CatalogModel, CatalogProvider } from "@api/types";

import { DataTable, type Column, type DataTableHandle } from "@/components/data-table";
import { LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { CheckboxGroup } from "@/components/ui/checkbox-group";
import { Code } from "@/components/ui/code";
import { IconButton } from "@/components/ui/controls";
import { NativeSelect } from "@/components/ui/fields";
import { Section } from "@/components/ui/layout";
import { RadioGroup } from "@/components/ui/radio-group";
import { SearchField } from "@/components/ui/search-field";
import { StatusBadge } from "@/components/ui/status";
import { contextText, filterPage, keyed, namesModel, priceShort, priceText, providersById, splitRef, withVariant, type CatalogFilter } from "@/lib/catalog";
import { absoluteTime, plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { labelOf, providerKey, type Slot, type Staged } from "@/lib/models";
import { Link } from "@/lib/router";
import { useCatalog } from "@/lib/settings";

import { KeyBadge, KeyHints, RefText } from "./model-parts";

const PRICES: ReadonlyArray<readonly [string, string]> = [
  ["", "Any price"],
  ["0.5", "Up to $0.50 in"],
  ["2", "Up to $2 in"],
  ["10", "Up to $10 in"],
];

const FILTERS = [
  { value: "keyed", label: "Key on the box" },
  { value: "tools", label: "Uses tools" },
] as const;

const FIRST_READ = "Reading the harness's model catalog… The first read after a harness update takes a few seconds.";

/** The model's own name, when it says more than its reference. */
const shownName = (model: CatalogModel): string => (model.name !== "" && model.name !== model.ref.split("/").slice(1).join("/") ? model.name : "");

function columns(providers: Map<string, CatalogProvider>, current: string | undefined): Array<Column<CatalogModel>> {
  return [
    {
      id: "model",
      header: "Model",
      cell: (model) => {
        const aliases = model.aliases ?? [];
        return (
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <RefText text={model.ref} />
              {namesModel(model, current) ? <StatusBadge tone="info">current</StatusBadge> : null}
              {model.tools === false ? <StatusBadge tone="warn">no tools</StatusBadge> : null}
              {providers.get(model.provider)?.custom === true ? <StatusBadge tone="neutral">custom</StatusBadge> : null}
            </div>
            {shownName(model) !== "" || aliases.length > 0 ? (
              <div className="flex flex-wrap gap-x-2 text-meta text-muted-foreground">
                {shownName(model) !== "" ? <span>{shownName(model)}</span> : null}
                {aliases.length > 0 ? <span>aliases: {aliases.join(", ")}</span> : null}
              </div>
            ) : null}
          </div>
        );
      },
    },
    {
      id: "price",
      header: "$ in/out",
      align: "right",
      className: "whitespace-nowrap",
      cell: (model) => (
        <span title={priceText(model.cost)} className={model.cost === null ? "text-muted-foreground" : undefined}>
          {priceShort(model.cost)}
        </span>
      ),
    },
    // the narrow panel drops the variants first, then the context (as the terminal does)
    { id: "context", header: "Context", align: "right", className: "hidden whitespace-nowrap @sm:table-cell", cell: (model) => contextText(model.context) },
    { id: "key", header: "Key", className: "whitespace-nowrap", cell: (model) => <KeyBadge state={providerKey(providers.get(model.provider))} /> },
    {
      id: "variants",
      header: "Variants",
      align: "right",
      className: "hidden @md:table-cell",
      cell: (model) =>
        model.variants.length > 0 ? <span title={model.variants.join(", ")}>{model.variants.length}</span> : <span className="text-muted-foreground">–</span>,
    },
  ];
}

/**
 * The search for one row of the roles table, beside or below it: the harness searches its catalog as the person types,
 * the page filters its answer (providers with a key first). ↑ ↓ Enter from the search field drive the table, Esc goes back
 * to the roles. A model with variants asks for one; one without is staged at once.
 */
export function ModelSearch({
  slot,
  harness,
  current,
  filter,
  onFilter,
  onStage,
  onClose,
}: {
  slot: Slot;
  /** The harness whose catalog is searched (none: the harness of runs that name none). */
  harness?: string | undefined;
  /** The row's model now (its staged one first; a role on the default, the default's): marked, the cursor's start. */
  current: string | undefined;
  filter: CatalogFilter;
  onFilter: (filter: CatalogFilter) => void;
  onStage: (staged: Staged) => void;
  onClose: () => void;
}) {
  const [chosen, setChosen] = useState<{ model: CatalogModel; provider: CatalogProvider | undefined } | null>(null);
  const title = slot === "default" || slot === "small" ? `Choose ${labelOf(slot)}` : `Choose a model for ${labelOf(slot)}`;
  const choose = (model: CatalogModel, provider: CatalogProvider | undefined) => {
    if (model.variants.length === 0 && (keyed(provider) || provider?.one_key !== false)) onStage({ ref: model.ref, model, provider });
    else setChosen({ model, provider });
  };
  return (
    <Section level={3} icon={KIND_ICONS.model} title={title} actions={<IconButton icon={X} label="Close the search" onClick={onClose} />} className="@container">
      {chosen === null ? (
        <Results harness={harness} current={current} filter={filter} onFilter={onFilter} onChoose={choose} onClose={onClose} />
      ) : !keyed(chosen.provider) && chosen.provider?.one_key === false ? (
        <ManyKeys provider={chosen.model.provider} onBack={() => setChosen(null)} />
      ) : (
        <VariantChoice model={chosen.model} current={current} onBack={() => setChosen(null)} onChoose={(ref) => onStage({ ref, model: chosen.model, provider: chosen.provider })} />
      )}
    </Section>
  );
}

function Results({
  harness,
  current,
  filter,
  onFilter,
  onChoose,
  onClose,
}: {
  harness: string | undefined;
  current: string | undefined;
  filter: CatalogFilter;
  onFilter: (filter: CatalogFilter) => void;
  onChoose: (model: CatalogModel, provider: CatalogProvider | undefined) => void;
  onClose: () => void;
}) {
  const priceId = useId();
  const table = useRef<DataTableHandle>(null);
  const catalog = useCatalog(filter.query.trim(), harness);
  const answer = catalog.data;
  const providers = answer !== undefined ? providersById(answer) : new Map<string, CatalogProvider>();
  const models = answer !== undefined ? filterPage(answer, filter) : [];
  const more = answer?.next !== undefined && answer.next !== "";
  const marked = models.find((model) => namesModel(model, current))?.ref;
  const checked = FILTERS.flatMap(({ value }) => (filter[value] ? [value] : []));
  return (
    <div className="space-y-3">
      <SearchField
        label="Search the models"
        placeholder="Search by provider, model, name or alias"
        value={filter.query}
        onSearch={(query) => onFilter({ ...filter, query })}
        searching={catalog.isFetching}
        autoFocus
        onKeyDown={(event) => table.current?.keyDown(event)}
      />
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <CheckboxGroup
          label="Filters"
          hideLabel
          orientation="horizontal"
          options={FILTERS}
          value={checked}
          onChange={(values) => onFilter({ ...filter, keyed: values.includes("keyed"), tools: values.includes("tools") })}
        />
        <span className="w-40">
          <label className="sr-only" htmlFor={priceId}>
            Price per million input tokens
          </label>
          <NativeSelect
            id={priceId}
            className="h-8"
            value={filter.maxInput === null ? "" : String(filter.maxInput)}
            onChange={(event) => onFilter({ ...filter, maxInput: event.target.value === "" ? null : Number(event.target.value) })}
          >
            {PRICES.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </NativeSelect>
        </span>
      </div>
      {answer === undefined && catalog.isError ? (
        <LoadFailed title="Could not read the model catalog" error={catalog.error} />
      ) : (
        <DataTable
          ref={table}
          caption="Models"
          columns={columns(providers, current)}
          rows={models}
          rowKey={(model) => model.ref}
          selection={{ selected: marked, onSelect: (model) => onChoose(model, providers.get(model.provider)), onEscape: onClose }}
          loading={catalog.isFetching}
          loadingLabel={answer === undefined ? FIRST_READ : "Searching the harness's catalog…"}
          empty="No model matches."
          scroll
          count={false}
        />
      )}
      {answer !== undefined ? (
        <div className="space-y-1 text-label text-muted-foreground">
          <p role="status">
            {plural(models.length, "model")}
            {more ? " · more models match. Type to narrow the list." : ""}
          </p>
          <p>
            The harness's {answer.source} catalog, built {absoluteTime(answer.built_at)}.
          </p>
        </div>
      ) : null}
      <KeyHints
        hints={[
          ["↑↓", "move"],
          ["Enter", "choose"],
          ["Esc", "back to the roles"],
        ]}
      />
    </div>
  );
}

/** The model's variant: "No variant" first (the model's own default), the row's current one chosen to start with. */
function VariantChoice({ model, current, onBack, onChoose }: { model: CatalogModel; current: string | undefined; onBack: () => void; onChoose: (ref: string) => void }) {
  const now = splitRef(current ?? "").variant;
  const [variant, setVariant] = useState(namesModel(model, current) && model.variants.includes(now) ? now : "");
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    form.current?.querySelector<HTMLInputElement>("input:checked")?.focus();
  }, []);
  const own = model.default_variant !== undefined && model.default_variant !== "" ? `The model's own default (${model.default_variant}).` : "The model's own default.";
  const onKeyDown = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onBack();
    } else if (event.key === "Enter" && event.target instanceof HTMLInputElement) {
      event.preventDefault();
      onChoose(withVariant(model.ref, variant));
    }
  };
  return (
    <form
      ref={form}
      className="space-y-3"
      onKeyDown={onKeyDown}
      onSubmit={(event) => {
        event.preventDefault();
        onChoose(withVariant(model.ref, variant));
      }}
    >
      <p className="text-body text-muted-foreground">
        <Code>{model.ref}</Code>
        {shownName(model) !== "" ? ` (${shownName(model)})` : ""}: {priceText(model.cost)}
        {contextText(model.context) !== "" ? `, ${contextText(model.context)} context` : ""}.
      </p>
      <RadioGroup
        label="Variant"
        options={[{ value: "", label: "No variant", description: own }, ...model.variants.map((name) => ({ value: name, label: name }))]}
        value={variant}
        onChange={setVariant}
      />
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="ghost" onClick={onBack}>
          <ArrowLeft aria-hidden="true" />
          Back
        </Button>
        <Button type="submit">Choose</Button>
      </div>
      <KeyHints
        hints={[
          ["↑↓", "variant"],
          ["Enter", "choose"],
          ["Esc", "back to the models"],
        ]}
      />
    </form>
  );
}

function ManyKeys({ provider, onBack }: { provider: string; onBack: () => void }) {
  return (
    <div
      className="space-y-3"
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        event.preventDefault();
        event.stopPropagation();
        onBack();
      }}
    >
      <Alert variant="danger" title={`abox cannot run ${provider} with one key`}>
        This provider needs more than an API key. Configure it in the providers section of the box's configuration instead. The{" "}
        <Link to="/settings/providers" className="underline">
          Providers page
        </Link>{" "}
        shows the state of its key.
      </Alert>
      <Button variant="ghost" onClick={onBack} autoFocus>
        <ArrowLeft aria-hidden="true" />
        Back
      </Button>
    </div>
  );
}
