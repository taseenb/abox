import { lazy, Suspense, useEffect, useState } from "react";

import { chunkFailed, ErrorBoundary } from "@/components/error-boundary";
import { Button } from "@/components/ui/button";
import { IconButton } from "@/components/ui/controls";
import { Dialog } from "@/components/ui/dialog";
import { Tooltip } from "@/components/ui/overlay";
import { KIND_ICONS } from "@/lib/icons";

/**
 * The header's "Ask abox" button and its key, `?`: they open the ask panel over any page but the Ask page, where the
 * shell leaves them out. The panel is a chunk of its own, fetched on the first open, so the first load does not carry
 * it.
 */

export const ASK_KEY = "?";

/**
 * The panel cannot be shown: the browser could not fetch its code (most often a tab opened before `abox upgrade`
 * replaced the build), or, with `error`, it failed to draw. The header draws the panel, above the page's error
 * boundary: without one of its own, a failed draw would unmount the whole app.
 */
function AskUnavailable({ onClose, error }: { onClose: () => void; error?: Error }) {
  const drawn = error !== undefined && !chunkFailed(error);
  return (
    <Dialog
      title={drawn ? "Ask abox could not be shown" : "Ask abox could not be loaded"}
      onClose={onClose}
      actions={
        <>
          <Button variant="outline" onClick={onClose}>
            Close
          </Button>
          <Button onClick={() => window.location.reload()}>Reload</Button>
        </>
      }
    >
      {drawn ? (
        <p>The panel hit an unexpected error: {error.message}. Asking changed nothing on the box. Close this dialog to continue, or reload the page.</p>
      ) : (
        <p>The browser could not load the panel&apos;s code. The box&apos;s web UI may have changed since this tab was opened. Reload the page to get the new version.</p>
      )}
    </Dialog>
  );
}

const AskPanel = lazy(() =>
  import("@/components/ask/ask-panel").then(
    (module) => ({ default: module.AskPanel }),
    () => ({ default: AskUnavailable }),
  ),
);

/** `?` opens the panel, except as a character typed in a field, with a modifier, or over another dialog. */
function isAskKey(event: KeyboardEvent): boolean {
  if (event.key !== ASK_KEY || event.ctrlKey || event.metaKey || event.altKey || event.repeat || event.defaultPrevented) return false;
  const target = event.target;
  if (target instanceof HTMLElement && (target.isContentEditable || target.closest("input, textarea, select, [contenteditable]") !== null)) return false;
  return document.querySelector('[aria-modal="true"]') === null;
}

export function AskLauncher() {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!isAskKey(event)) return;
      event.preventDefault();
      setOpen(true);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return (
    <>
      <Tooltip content={`Ask abox (${ASK_KEY})`}>
        <IconButton icon={KIND_ICONS.ask} label="Ask abox" tooltip={false} aria-haspopup="dialog" aria-expanded={open} aria-keyshortcuts={ASK_KEY} onClick={() => setOpen(true)} />
      </Tooltip>
      {open ? (
        <ErrorBoundary fallback={(error) => <AskUnavailable error={error} onClose={() => setOpen(false)} />}>
          <Suspense fallback={null}>
            <AskPanel onClose={() => setOpen(false)} />
          </Suspense>
        </ErrorBoundary>
      ) : null}
    </>
  );
}
