import { useId, useState, type FormEvent } from "react";

import type { OpConfigApplied, OpExtension, OpExtUpdatePlan } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { RootGate, rootEquivalent, UpdateAnswer } from "@/components/config/consent";
import { Loading } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/fields";
import { sourceLine } from "@/lib/config";

import { nameOf } from "./ext";

/**
 * The page never names a source: the box clones the URL it recorded. With back (the kept tree's version, ext.status's
 * previous) the box stages the tree the last update replaced instead (ext.update with back), with the same consent.
 */
export function UpdateDialog({
  ext,
  back,
  onClose,
  onDone,
}: {
  ext: OpExtension;
  back?: string;
  onClose: () => void;
  onDone: (result: OpConfigApplied, version: string) => void;
}) {
  const recorded = ext.source?.ref ?? "";
  const [ref, setRef] = useState(back !== undefined ? "" : recorded);
  const planCall = useOp<OpExtUpdatePlan>({ reads: false });
  const applyCall = useOp<OpConfigApplied>();
  const [planned, setPlanned] = useState<{ ref: string; answer: OpExtUpdatePlan } | null>(null);
  const [typed, setTyped] = useState("");
  const formId = `${useId()}form`;
  const refId = useId();
  // the recorded ref is not sent: the box fetches it again (a commit has nothing to fetch: pinned)
  const argsOf = (r: string) => ({ id: ext.id, ...(r !== "" && r !== recorded ? { ref: r } : {}) });
  // back is the plan's: the apply step takes the staged tree's digest, as an update's does
  const planArgs = (r: string) => (back !== undefined ? { id: ext.id, back: true } : argsOf(r));
  const plan = (event: FormEvent) => {
    event.preventDefault();
    const r = ref.trim();
    applyCall.reset();
    setPlanned(null);
    setTyped("");
    planCall.mutate({ name: "ext.update", args: { ...planArgs(r), step: "plan" } }, { onSuccess: (answer) => setPlanned({ ref: r, answer }) });
  };
  const gated = rootEquivalent(planned?.answer.consent);
  const apply = () => {
    if (planned === null || planned.answer.digest === "" || (gated && typed !== ext.id)) return;
    const version = planned.answer.consent?.version ?? "";
    const allow = gated ? { allow_root_equivalent: true } : {};
    applyCall.mutate(
      { name: "ext.update", args: { ...argsOf(planned.ref), ...allow, step: "apply", digest: planned.answer.digest } },
      { onSuccess: (result) => onDone(result, version) },
    );
  };
  const failure = planCall.isError ? planCall.error : applyCall.isError ? applyCall.error : null;
  if (failure !== null && needsFreshLogin(failure)) return <FreshLinkDialog detail={failure.message} onClose={onClose} />;
  const busy = planCall.isPending || applyCall.isPending;
  const ready =
    planned !== null &&
    planned.answer.digest !== "" &&
    ref.trim() === planned.ref &&
    !applyCall.isError &&
    (!gated || typed === ext.id);
  return (
    <Dialog
      wide
      title={back !== undefined ? `Put ${nameOf(ext)} back to ${back}` : `Update ${nameOf(ext)}`}
      onClose={busy ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {failure !== null ? "Close" : "Cancel"}
          </Button>
          <Button variant={ready ? "outline" : "default"} type="submit" form={formId} disabled={busy}>
            {planCall.isPending ? "Planning…" : planned === null ? "Plan" : "Plan again"}
          </Button>
          <Button onClick={apply} disabled={busy || !ready}>
            {applyCall.isPending ? "Applying…" : "Apply"}
          </Button>
        </>
      }
    >
      {back !== undefined ? (
        <p>
          The box stages the tree it kept from before the last update ({back}) beside the installed tree, and shows what changes. Nothing changes until you apply it.
        </p>
      ) : (
        <p>
          The box fetches {ext.source !== undefined ? sourceLine(ext.source) : "its repository"} again at this ref, stages it beside the installed tree, and shows what
          changes. Nothing changes until you apply it.
        </p>
      )}
      <form id={formId} onSubmit={plan} autoComplete="off">
        {back === undefined ? (
          <Field label="Ref (a branch, a tag or a commit)" htmlFor={refId}>
            <TextInput id={refId} value={ref} onChange={(event) => setRef(event.target.value)} spellCheck={false} autoCapitalize="off" autoComplete="off" disabled={busy} />
          </Field>
        ) : null}
      </form>
      {planCall.isPending ? <Loading>Fetching and staging…</Loading> : null}
      {(planned?.answer.consent?.back ?? "") !== "" ? <Alert variant="info">Going {planned?.answer.consent?.back}.</Alert> : null}
      {planned !== null ? <UpdateAnswer answer={planned.answer} /> : null}
      {gated && planned !== null && planned.answer.digest !== "" ? <RootGate id={ext.id} verb="update" typed={typed} onTyped={setTyped} disabled={busy} /> : null}
      {failure !== null ? <OpFailure error={failure} /> : null}
    </Dialog>
  );
}
