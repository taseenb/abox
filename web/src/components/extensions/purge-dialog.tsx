import { useEffect, useId, useRef, useState, type FormEvent } from "react";

import type { OpExtChanged, OpExtension } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { Loading } from "@/components/states";
import { Button } from "@/components/ui/button";
import { PathList } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/fields";

import { nameOf } from "./ext";

/** Two steps: what it would delete, then the deletion with the extension's id typed to confirm. */
export function PurgeDialog({ ext, onClose, onDone }: { ext: OpExtension; onClose: () => void; onDone: (result: OpExtChanged) => void }) {
  const ask = useOp<OpExtChanged>({ reads: false });
  const purge = useOp<OpExtChanged>();
  const asked = useRef(false);
  const [typed, setTyped] = useState("");
  const inputId = useId();
  useEffect(() => {
    if (asked.current) return;
    asked.current = true;
    ask.mutate({ name: "ext.purge", args: { id: ext.id } });
  }, [ask, ext.id]);
  const failure = ask.isError ? ask.error : purge.isError ? purge.error : null;
  if (failure !== null && needsFreshLogin(failure)) return <FreshLinkDialog detail={failure.message} onClose={onClose} />;
  const targets = ask.data?.targets ?? [];
  const run = (event: FormEvent) => {
    event.preventDefault();
    if (typed !== ext.id) return;
    purge.mutate({ name: "ext.purge", args: { id: ext.id, confirm: ext.id } }, { onSuccess: onDone });
  };
  return (
    <Dialog
      title={`Purge ${nameOf(ext)}'s data?`}
      onClose={purge.isPending ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={purge.isPending} data-autofocus>
            {failure !== null ? "Close" : "Cancel"}
          </Button>
          <Button variant="danger" type="submit" form={inputId + "form"} disabled={purge.isPending || ask.data === undefined || typed !== ext.id}>
            {purge.isPending ? "Purging…" : "Purge"}
          </Button>
        </>
      }
    >
      {ask.isPending ? <Loading>Asking the box what it would delete…</Loading> : null}
      {ask.data !== undefined ? (
        targets.length > 0 ? (
          <>
            <p>This deletes the following, and you cannot undo it:</p>
            <PathList aria-label="What it deletes">
              {targets.map((target) => (
                <li key={target}>{target}</li>
              ))}
            </PathList>
          </>
        ) : (
          <p>The box has no data of {nameOf(ext)}'s to delete.</p>
        )
      ) : null}
      <form id={inputId + "form"} onSubmit={run} autoComplete="off">
        <Field label={`Type ${ext.id} to confirm`} htmlFor={inputId}>
          <TextInput id={inputId} value={typed} onChange={(event) => setTyped(event.target.value)} spellCheck={false} autoCapitalize="off" autoComplete="off" />
        </Field>
      </form>
      {failure !== null ? <OpFailure error={failure} /> : null}
    </Dialog>
  );
}
