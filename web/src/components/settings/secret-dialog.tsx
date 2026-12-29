import { useId, type FormEvent, type InputHTMLAttributes, type ReactNode } from "react";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, TextInput } from "@/components/ui/fields";
import { useFreshLogin, type SecretOp } from "@/lib/settings";

export const STALE = "this needs a login of the last 10 minutes";

/** Never given a value by the page (a key is never rendered back); cleared as its form is sent. */
export function SecretField({ label, name, hint, ...props }: { label: string; name: string; hint?: ReactNode } & Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "defaultValue" | "type" | "name">) {
  const id = useId();
  return (
    <Field label={label} htmlFor={id}>
      <TextInput id={id} name={name} type="password" autoComplete="new-password" spellCheck={false} autoCapitalize="off" required {...props} />
      {hint !== undefined ? <span className="text-label text-muted-foreground">{hint}</span> : null}
    </Field>
  );
}

export interface SecretDialogProps {
  title: ReactNode;
  children: ReactNode;
  fields: ReactNode;
  confirm: string;
  pending: string;
  op: SecretOp;
  /** True when done (the dialog closes). The form is already cleared when this runs. */
  send: (data: FormData) => Promise<boolean>;
  onClose: () => void;
}

export function SecretDialog({ title, children, fields, confirm, pending, op, send, onClose }: SecretDialogProps) {
  const fresh = useFreshLogin();
  const formId = `${useId()}form`;
  const close = () => {
    op.reset();
    onClose();
  };
  if (fresh === false) return <FreshLinkDialog detail={STALE} onClose={close} />;
  if (op.error !== null && needsFreshLogin(op.error)) return <FreshLinkDialog detail={(op.error as Error).message} onClose={close} />;
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    form.reset();
    void send(data).then((done) => {
      if (done) close();
    });
  };
  return (
    <Dialog
      title={title}
      onClose={op.pending ? undefined : close}
      actions={
        <>
          <Button variant="ghost" onClick={close} disabled={op.pending}>
            Cancel
          </Button>
          <Button type="submit" form={formId} disabled={op.pending || fresh === null}>
            {op.pending ? pending : op.error !== null ? "Try again" : confirm}
          </Button>
        </>
      }
    >
      {children}
      <form id={formId} onSubmit={onSubmit} className="space-y-3" autoComplete="off">
        <fieldset disabled={op.pending} className="space-y-3">
          {fields}
        </fieldset>
      </form>
      {op.error !== null ? <OpFailure error={op.error} /> : null}
    </Dialog>
  );
}
