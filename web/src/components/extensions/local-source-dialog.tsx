import type { OpExtension } from "@api/types";

import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { sourceLine } from "@/lib/config";

import { nameOf } from "./ext";

/** Its source was on the admin's machine, so the CLI updates it. */
export function LocalSourceDialog({ ext, onClose }: { ext: OpExtension; onClose: () => void }) {
  const what = ext.source?.kind === "zip" ? "zip" : "folder";
  return (
    <Dialog
      title={`Update ${nameOf(ext)}`}
      onClose={onClose}
      actions={
        <Button data-autofocus onClick={onClose}>
          Close
        </Button>
      }
    >
      <p>
        {nameOf(ext)} came from {ext.source !== undefined ? sourceLine(ext.source) : `a ${what}`} on your computer, so the box cannot fetch it again. Update it from your
        computer with the new {what}:
      </p>
      <p>
        <Code>{`abox ext update ${ext.id} --from PATH`}</Code>
      </p>
      <p>
        If you have several boxes, run <Code>{`abox -b BOX ext update ${ext.id} --from PATH`}</Code>. The command shows what changes and asks before it applies the update.
      </p>
    </Dialog>
  );
}
