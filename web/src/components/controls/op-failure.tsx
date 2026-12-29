import { KeyRound } from "lucide-react";

import { Alert } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { ApiFailure } from "@/lib/api";
import { switchUrl, useBox } from "@/lib/box";

export const sentence = (text: string): string => (text === "" ? text : `${text.charAt(0).toUpperCase()}${text.slice(1)}${/[.!?]$/.test(text) ? "" : "."}`);

/** A stale login: the page offers a fresh link instead of an error. */
export const needsFreshLogin = (error: unknown): boolean => error instanceof ApiFailure && error.kind === "fresh-login";

/** The box's words for an apply that failed only in extensions (apply.NotAppliedWords): the core applied the configuration. */
export function appliedButFailed(ids: string[]): string {
  return ids.length === 1 ? `The configuration was applied, but extension ${ids[0]} failed` : `The configuration was applied, but extensions ${ids.join(", ")} failed`;
}

export function OpFailure({ error }: { error: unknown }) {
  const message = error instanceof Error ? error.message : "the operation failed";
  const failed = error instanceof ApiFailure ? error.extensionsFailed : undefined;
  return (
    <Alert variant="danger" title={failed !== undefined && failed.length > 0 ? appliedButFailed(failed) : "The box could not do this"}>
      {sentence(message)}
    </Alert>
  );
}

/** One click mints it when `abox web` runs in the foreground on the person's computer; otherwise the commands do. */
export function FreshLinkDialog({ detail, onClose }: { detail: string; onClose: () => void }) {
  const box = useBox();
  const service = box.switch !== null && box.box !== null ? switchUrl(box.switch, "fresh", box.box) : null;
  return (
    <Dialog
      title={
        <span className="flex items-center gap-2">
          <KeyRound aria-hidden="true" className="size-4" /> This needs a fresh login link
        </span>
      }
      onClose={onClose}
      actions={
        service !== null ? (
          <>
            <Button variant="outline" onClick={onClose}>
              Close
            </Button>
            <a data-autofocus href={service} className={buttonVariants()}>
              Log in again
            </a>
          </>
        ) : (
          <Button data-autofocus onClick={onClose}>
            Close
          </Button>
        )
      }
    >
      <p>{sentence(detail)}</p>
      {service !== null ? (
        <p>
          Log in again through <Code>abox web</Code> on your computer, then try again. If <Code>abox web</Code> needs the box's sudo password, it asks for it in the
          terminal where it runs.
        </p>
      ) : (
        <p>
          To get a new link, run <Code>abox web</Code> on your computer, or <Code>sudo abox web</Code> on the box. With several boxes, run{" "}
          <Code>abox -b BOX web</Code>. Open the link, then try again.
        </p>
      )}
    </Dialog>
  );
}
