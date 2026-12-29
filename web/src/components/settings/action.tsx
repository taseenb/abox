import type { ReactNode } from "react";

import { FreshLinkDialog, needsFreshLogin } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { Button, type ButtonProps } from "@/components/ui/button";

export function ActionButton({ op, args, label, pending, icon, variant = "outline" }: { op: string; args: object; label: string; pending: string; icon?: ReactNode; variant?: ButtonProps["variant"] }) {
  const call = useOp<unknown>();
  return (
    <span className="inline-flex flex-col items-end gap-1">
      <Button variant={variant} size="sm" disabled={call.isPending} onClick={() => call.mutate({ name: op, args })}>
        {icon}
        {call.isPending ? pending : label}
      </Button>
      {call.isError && needsFreshLogin(call.error) ? <FreshLinkDialog detail={call.error.message} onClose={() => call.reset()} /> : null}
      {call.isError && !needsFreshLogin(call.error) ? (
        <span role="alert" className="max-w-xs text-right text-label text-destructive">
          {call.error.message}
        </span>
      ) : null}
    </span>
  );
}
