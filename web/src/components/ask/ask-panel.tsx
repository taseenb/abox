import { useState } from "react";

import { Sheet } from "@/components/ui/sheet";
import { KIND_ICONS } from "@/lib/icons";
import { Link } from "@/lib/router";

import { AskForm } from "./ask-form";
import { useAsk } from "./ask-state";
import { Examples, Thread } from "./ask-thread";

/**
 * The ask panel: a side sheet over any page with this tab's thread, the one the Ask page shows. The app shell holds the
 * thread, so closing the panel keeps it.
 */

/** The panel scrolls in its sheet: a new question, then its outcome, brings the last exchange's start into view. */
const intoView = (last: HTMLElement) => last.scrollIntoView?.({ block: "start" });

export function AskPanel({ onClose }: { onClose: () => void }) {
  const { entries, busy, ask } = useAsk();
  const [draft, setDraft] = useState("");
  return (
    <Sheet
      title="Ask abox"
      icon={KIND_ICONS.ask}
      description={
        <>
          Ask questions about abox and this box. The abox agent&apos;s model answers them.{" "}
          {/* the page is the panel (the header hides its button there): going to it closes this */}
          <Link to="/ask" onClick={onClose} className="rounded-sm font-medium text-foreground underline decoration-muted-foreground underline-offset-2 hover:decoration-foreground">
            Open as a page
          </Link>
        </>
      }
      wide
      onClose={onClose}
      footer={<AskForm draft={draft} onDraft={setDraft} layout="panel" />}
    >
      {entries.length === 0 ? <Examples onPick={ask} disabled={busy} /> : <Thread follow={intoView} />}
    </Sheet>
  );
}
