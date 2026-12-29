import { useQueries } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";

import type { OpLoggedIn, OpModelSet, OpPlanned } from "@api/types";

import { PlanView } from "@/components/config/plan";
import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { Loading } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { List, Row } from "@/components/ui/list";
import { Spinner } from "@/components/ui/spinner";
import { StatusBadge } from "@/components/ui/status";
import { api, ApiFailure } from "@/lib/api";
import { plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { keyNeeded, labelOf, savedText, setArgs, type Change, type Said, type Slot } from "@/lib/models";
import { Link } from "@/lib/router";
import { useFreshLogin, useSettingsRefresh } from "@/lib/settings";
import type { Tone } from "@/lib/tones";

import { RefText, Unset } from "./model-parts";
import { SecretField, STALE } from "./secret-dialog";

type RowState = "saving" | "saved" | "failed" | "stale";

/** A plan with the count of the box's writes it was made after: its digest is good while that count stands. */
interface Known {
  planned: OpPlanned;
  writes: number;
}

const keyField = (provider: string) => `key-${provider}`;

/**
 * Review and save: the changes (role, was, now) and each one's plan, then each change written in the page's order as
 * `model set` does: its provider's key first when the box has none (sealed and tested), the plan, its apply. A change's
 * reviewed plan is applied as it is while the box has written nothing since; after a write the next one is planned
 * again. The first failure stops the writes: the rest stay staged, and saving again starts from the failed one.
 */
export function ModelSave({
  changes,
  harness,
  onSaved,
  onClose,
}: {
  changes: Change[];
  /** The harness whose models change (none: the harness of runs that name none). */
  harness?: string | undefined;
  onSaved: (slot: Slot, said: Said) => void;
  onClose: () => void;
}) {
  const formId = `${useId()}form`;
  const [list] = useState(changes);
  const providers = [...new Set(list.flatMap((change) => keyNeeded(change.now) ?? []))];
  const fresh = useFreshLogin();
  const refresh = useSettingsRefresh();
  // with a key to seal (a sensitive operation), nothing is asked of the box before the login is known to be fresh
  const ready = providers.length === 0 || fresh === true;
  const plans = useQueries({
    queries: list.map((change) => ({
      queryKey: ["model-plan", harness ?? "", change.slot, change.now.ref],
      queryFn: () => api.op<OpPlanned>("model.set", { ...setArgs(change, harness), step: "plan" }),
      enabled: ready,
      retry: false,
      staleTime: Infinity,
      gcTime: 0,
      refetchOnWindowFocus: false,
      refetchOnReconnect: false,
    })),
  });
  const writes = useRef(0);
  const [replanned, setReplanned] = useState<Partial<Record<Slot, Known>>>({});
  const [state, setState] = useState<Partial<Record<Slot, RowState>>>({});
  const [sealed, setSealed] = useState<string[]>([]);
  const [failure, setFailure] = useState<unknown>(null);
  const [running, setRunning] = useState(false);

  const planOf = (index: number, slot: Slot): Known | undefined => {
    const reviewed = plans[index]?.data;
    return replanned[slot] ?? (reviewed !== undefined ? { planned: reviewed, writes: 0 } : undefined);
  };
  const planFailure = plans.find((plan) => plan.isError)?.error ?? null;
  const shownFailure = failure ?? planFailure;
  if ((providers.length > 0 && fresh === false) || (shownFailure !== null && needsFreshLogin(shownFailure))) {
    const detail = shownFailure instanceof Error ? shownFailure.message : `adding ${providers.join(" and ")}'s key: ${STALE}`;
    return <FreshLinkDialog detail={detail} onClose={onClose} />;
  }

  const save = async (data: FormData) => {
    setRunning(true);
    setFailure(null);
    const keys = new Set(sealed);
    const mark = (slot: Slot, row: RowState) => setState((now) => ({ ...now, [slot]: row }));
    try {
      for (const [index, change] of list.entries()) {
        if (state[change.slot] === "saved") continue;
        mark(change.slot, "saving");
        try {
          const provider = keyNeeded(change.now);
          if (provider !== null && !keys.has(provider)) {
            await api.op<OpLoggedIn>("provider.login", { id: provider, key: String(data.get(keyField(provider)) ?? "").trim(), test: true });
            keys.add(provider);
            setSealed([...keys]);
            writes.current += 1;
            refresh({ reads: false, catalog: true });
          }
          let known = planOf(index, change.slot);
          if (known === undefined || known.writes !== writes.current) {
            known = { planned: await api.op<OpPlanned>("model.set", { ...setArgs(change, harness), step: "plan" }), writes: writes.current };
            setReplanned((now) => ({ ...now, [change.slot]: known }));
          }
          if (!known.planned.plan.valid || known.planned.digest === "") {
            mark(change.slot, "failed");
            return;
          }
          const result = await api.op<OpModelSet>("model.set", { ...setArgs(change, harness), step: "apply", digest: known.planned.digest });
          writes.current += 1;
          mark(change.slot, "saved");
          onSaved(change.slot, savedText(change, result));
        } catch (error) {
          if (error instanceof ApiFailure && error.stale !== undefined) {
            // the configuration changed under the plan: the plan as it is now, applied only when asked again
            const now: Known = { planned: error.stale, writes: writes.current };
            setReplanned((before) => ({ ...before, [change.slot]: now }));
            mark(change.slot, "stale");
          } else {
            mark(change.slot, "failed");
            setFailure(error);
          }
          return;
        }
      }
      onClose();
    } finally {
      setRunning(false);
      refresh(); // a refused key leaves its probe record; a write changes model.show
    }
  };
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    form.reset(); // the keys are read: the fields are cleared at once
    void save(data);
  };

  const settled = plans.every((plan) => !plan.isPending);
  const invalid = list.some((change, index) => state[change.slot] !== "saved" && planOf(index, change.slot)?.planned.plan.valid === false);
  const stale = list.some((change) => state[change.slot] === "stale");
  const anySaved = list.some((change) => state[change.slot] === "saved");
  const retry = list.some((change) => state[change.slot] === "failed" || state[change.slot] === "stale");
  const asking = providers.filter((provider) => !sealed.includes(provider));
  const left = list.filter((change) => state[change.slot] !== "saved").length;
  return (
    <Dialog
      wide
      title="Review and save"
      onClose={running ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={running} data-autofocus={asking.length === 0 ? true : undefined}>
            {anySaved || failure !== null ? "Close" : "Cancel"}
          </Button>
          <Button type="submit" form={formId} disabled={running || !ready || !settled || invalid || left === 0}>
            {running ? "Saving…" : retry ? "Try again" : `Save ${plural(left, "change")}`}
          </Button>
        </>
      }
    >
      <p>The box saves each change in this order and applies its configuration, as <Code>abox model set</Code> does.</p>
      <ChangeList list={list} state={state} />
      {list.map((change) =>
        change.now.model === undefined ? null : (
          <div key={change.slot} className="space-y-2 empty:hidden">
            {change.now.model.tools === false ? (
              <Alert variant="warning">
                {change.now.ref} reports no tool use. The agents depend on tools and may not work with it.
              </Alert>
            ) : null}
            {change.now.model.cost === null ? (
              <Alert variant="warning">
                {change.now.ref} has no price. Its cost counts as $0, and the cost limits do not apply to it.
              </Alert>
            ) : null}
          </div>
        ),
      )}
      <form id={formId} onSubmit={onSubmit} className="space-y-3" autoComplete="off">
        <fieldset disabled={running} className="space-y-3">
          {asking.map((provider, index) => (
            <div key={provider} className="space-y-3">
              <Alert variant="warning" title={`The box has no key for ${provider}`}>
                Add it here. The box seals it, and tests it where abox can, before it sets the model. You can also add it on the{" "}
                <Link to="/settings/providers" className="underline">
                  Providers page
                </Link>
                .
              </Alert>
              <SecretField label={`${provider} API key`} name={keyField(provider)} hint="Sealed on the box and never shown again." data-autofocus={index === 0 ? true : undefined} />
            </div>
          ))}
        </fieldset>
      </form>
      {stale ? (
        <Alert variant="warning">The configuration changed after the earlier plan was made. This is the new plan. Save again if it is still what you want.</Alert>
      ) : null}
      {failure !== null ? <OpFailure error={failure} /> : null}
      <div className="space-y-2">
        {list.map((change, index) => {
          const known = planOf(index, change.slot);
          const query = plans[index];
          return (
            <details key={change.slot} open={list.length === 1 || state[change.slot] === "stale" || known?.planned.plan.valid === false || query?.isError === true} className="kit-bordered px-3 py-2">
              <summary className="cursor-pointer text-meta text-foreground">
                The plan for {labelOf(change.slot)}
                {query?.isFetching ? <Spinner size="sm" className="ml-2 inline" /> : null}
              </summary>
              <div className="mt-3">
                {known !== undefined ? (
                  <PlanView plan={known.planned.plan} />
                ) : query?.isError ? (
                  <OpFailure error={query.error} />
                ) : (
                  <Loading>Planning…</Loading>
                )}
              </div>
            </details>
          );
        })}
      </div>
    </Dialog>
  );
}

const PROGRESS: Record<RowState, { tone: Tone; label: string }> = {
  saving: { tone: "running", label: "saving…" },
  saved: { tone: "ok", label: "saved" },
  failed: { tone: "error", label: "not saved" },
  stale: { tone: "warn", label: "plan changed" },
};

/** The changes in the order they are written: each role's model, the one it replaces first, and how its save went. */
function ChangeList({ list, state }: { list: Change[]; state: Partial<Record<Slot, RowState>> }) {
  return (
    <List label="The changes">
      {list.map((change) => {
        const progress = state[change.slot];
        return (
          <Row
            key={change.slot}
            icon={KIND_ICONS.role}
            title={change.slot}
            meta={
              <>
                {change.was !== undefined ? <RefText text={change.was.ref} /> : <Unset slot={change.slot} />}
                {" → "}
                {change.now.ref !== null ? <RefText text={change.now.ref} /> : <Unset slot={change.slot} />}
              </>
            }
            status={progress !== undefined ? <StatusBadge tone={PROGRESS[progress].tone}>{PROGRESS[progress].label}</StatusBadge> : undefined}
          />
        );
      })}
    </List>
  );
}
