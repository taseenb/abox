import { useState, type ReactNode } from "react";

import { Button, type ButtonProps } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "./op-failure";
import { useOp, type OpCall } from "./use-op";

export interface ConfirmOpProps<T> {
  call: OpCall;
  label: string;
  icon: ReactNode;
  variant?: ButtonProps["variant"];
  title: string;
  children: ReactNode;
  confirm: string;
  pending: string;
  onDone: (result: T) => void;
  /** How a failure shows (default: the box's `OpFailure`). */
  failure?: (error: unknown) => ReactNode;
}

/** A button that opens the confirmation (`ConfirmOpDialog`). */
export function ConfirmOp<T>({ call, label, icon, variant = "outline", title, children, confirm, pending, onDone, failure }: ConfirmOpProps<T>) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant={variant} size="sm" onClick={() => setOpen(true)}>
        {icon}
        {label}
      </Button>
      {open ? (
        <ConfirmOpDialog<T> call={call} title={title} confirm={confirm} pending={pending} danger={variant === "danger"} onClose={() => setOpen(false)} onDone={onDone} failure={failure}>
          {children}
        </ConfirmOpDialog>
      ) : null}
    </>
  );
}

/**
 * Asks before an operation and runs it, for a button or a menu item that opens it. It cannot be dismissed while the box
 * answers; a failure stays in it with Try again; a stale login asks for a fresh link.
 */
export function ConfirmOpDialog<T>({
  call,
  title,
  confirm,
  pending,
  danger = false,
  disabled = false,
  onClose,
  onDone,
  failure = (error) => <OpFailure error={error} />,
  children,
}: {
  call: OpCall;
  title: string;
  confirm: string;
  pending: string;
  danger?: boolean;
  /** The confirm button is off (a field in the dialog is not valid). */
  disabled?: boolean;
  onClose: () => void;
  onDone: (result: T) => void;
  failure?: (error: unknown) => ReactNode;
  children: ReactNode;
}) {
  const op = useOp<T>();
  const close = () => {
    op.reset();
    onClose();
  };
  if (op.isError && needsFreshLogin(op.error)) return <FreshLinkDialog detail={op.error.message} onClose={close} />;
  const run = () =>
    op.mutate(call, {
      onSuccess: (result) => {
        close();
        onDone(result);
      },
    });
  return (
    <Dialog
      title={title}
      onClose={op.isPending ? undefined : close}
      actions={
        <>
          <Button variant="ghost" onClick={close} disabled={op.isPending} data-autofocus>
            {op.isError ? "Close" : "Cancel"}
          </Button>
          <Button variant={danger ? "danger" : "default"} onClick={run} disabled={op.isPending || disabled}>
            {op.isPending ? pending : op.isError ? "Try again" : confirm}
          </Button>
        </>
      }
    >
      {children}
      {op.isError ? failure(op.error) : null}
    </Dialog>
  );
}
