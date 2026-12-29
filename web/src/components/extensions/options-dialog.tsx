import { useId, useState, type FormEvent } from "react";

import type { OpExtension } from "@api/types";

import { draftsOf, OptionsFields, optionsOf, type Drafts } from "@/components/config/options-form";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";

import { nameOf } from "./ext";

const optionsTitle = (ext: OpExtension): string => (ext.configured === true ? `${nameOf(ext)}'s options` : `Add ${nameOf(ext)}`);

export function OptionsDialog({ ext, onClose, onPlan }: { ext: OpExtension; onClose: () => void; onPlan: (options: Record<string, unknown>) => void }) {
  const [drafts, setDrafts] = useState<Drafts>(() => draftsOf(ext.options, ext.config));
  const formId = useId();
  const { options, problems } = optionsOf(ext.options, ext.config, drafts);
  const invalid = Object.keys(problems).length > 0;
  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!invalid) onPlan(options);
  };
  return (
    <Dialog
      wide
      title={optionsTitle(ext)}
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form={formId} disabled={invalid}>
            Plan
          </Button>
        </>
      }
    >
      <p>You can leave any option empty. The extension then uses its default. The plan checks the options on the box.</p>
      <form id={formId} onSubmit={onSubmit} autoComplete="off">
        <OptionsFields schema={ext.options} drafts={drafts} problems={problems} onChange={setDrafts} />
      </form>
    </Dialog>
  );
}
