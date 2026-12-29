import { useEffect, useState, type ReactNode } from "react";

import { FreshLinkDialog } from "@/components/controls/op-failure";
import { STALE } from "@/components/settings/secret-dialog";
import { useFreshLogin } from "@/lib/settings";

/** A stale login gets the fresh link before anything is typed; once fresh the dialog stays. */
export function FreshFirst({ detail = STALE, onClose, children }: { detail?: string; onClose: () => void; children: ReactNode }) {
  const fresh = useFreshLogin();
  const [passed, setPassed] = useState(false);
  if (fresh === true && !passed) setPassed(true);
  if (passed || fresh === true) return <>{children}</>;
  if (fresh === false) return <FreshLinkDialog detail={detail} onClose={onClose} />;
  return null;
}

export function FreshCheck({ detail = STALE, onDone }: { detail?: string; onDone: () => void }) {
  const fresh = useFreshLogin();
  useEffect(() => {
    if (fresh === true) onDone();
  }, [fresh, onDone]);
  return fresh === false ? <FreshLinkDialog detail={detail} onClose={onDone} /> : null;
}
