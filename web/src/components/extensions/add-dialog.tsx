import { useState } from "react";

import type { OpExtension } from "@api/types";

import { ConsentView, RootGate, rootEquivalent } from "@/components/config/consent";
import { FreshFirst } from "@/components/config/fresh";
import type { Said } from "@/components/config/frame";
import { appliedText, PlannedDialog, PlanWarnings } from "@/components/config/plan";

import { nameOf } from "./ext";

/** An outside one whose tree the catalog kept is shown again as its consent showed it, read-only. */
export function AddDialog({ ext, options, onClose, onSaid }: { ext: OpExtension; options: Record<string, unknown>; onClose: () => void; onSaid: (said: Said) => void }) {
  const configured = ext.configured === true;
  const again = !configured && ext.origin === "outside";
  const title = configured ? `Change ${nameOf(ext)}'s options?` : again ? `Add ${nameOf(ext)} again?` : `Add ${nameOf(ext)}?`;
  const [typed, setTyped] = useState("");
  return (
    <FreshFirst onClose={onClose}>
      <PlannedDialog
        title={title}
        op="ext.add"
        args={{ id: ext.id, options }}
        onClose={onClose}
        details={(planned) => (
          <>
            <PlanWarnings planned={planned} />
            {planned.consent !== undefined ? (
              <>
                <ConsentView consent={planned.consent} />
                {rootEquivalent(planned.consent) ? <RootGate id={ext.id} verb="add" typed={typed} onTyped={setTyped} /> : null}
              </>
            ) : null}
          </>
        )}
        applyArgs={(planned) => (rootEquivalent(planned.consent) ? { allow_root_equivalent: true } : {})}
        confirmed={(planned) => !rootEquivalent(planned.consent) || typed === ext.id}
        onApplied={(result) => {
          onClose();
          onSaid(appliedText(result, configured ? `${nameOf(ext)}'s options are changed` : `${nameOf(ext)} is added`));
        }}
      >
        {again ? (
          <p>
            Its tree is the one approved when it was added{ext.source !== undefined ? ` (${ext.source.added_at.slice(0, 10)})` : ""}: read what it does
            again before you add it.
          </p>
        ) : null}
      </PlannedDialog>
    </FreshFirst>
  );
}
