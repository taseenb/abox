import { HardDrive, Server, Unplug } from "lucide-react";

import { ConfigFrame } from "@/components/config/frame";
import { buttonVariants } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/controls";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { boxesInOrder, manageUrl, useBox, type BoxState } from "@/lib/box";
import { absoluteTime } from "@/lib/format";
import { useTitle } from "@/lib/title";

const STATES: Record<BoxState, { word: string; tone: "ok" | "neutral" }> = {
  on: { word: "connected", tone: "ok" },
  off: { word: "disconnected", tone: "neutral" },
  unknown: { word: "not checked", tone: "neutral" },
};

/**
 * The boxes of the person's computer. The list and the data are there, not on this box, so every button here is a link
 * to the client's own service, which asks before it changes anything. Where it does not run, the commands do the same.
 */
export function ConfigBoxesPage() {
  useTitle("Boxes");
  const box = useBox();
  const service = box.box !== null ? box.switch : null;
  const link = (kind: "remove" | "purge", name: string) =>
    service !== null && box.box !== null ? (
      <a href={manageUrl(service, kind, box.box, name)} aria-label={kind === "remove" ? `Remove ${name}` : `Delete the data kept for ${name}`} className={buttonVariants({ variant: "outline", size: "xs" })}>
        {kind === "remove" ? "Remove" : "Delete data"}
      </a>
    ) : null;
  const kept = box.kept ?? [];
  const left = kept.filter((name) => !box.boxes.some((entry) => entry.name === name));
  return (
    <ConfigFrame current="/config/boxes">
      <Section
        icon={Server}
        title="Boxes"
        description={
          <>
            The boxes in the list on your computer. If you remove one, the box itself does not change.
            {box.seen !== undefined ? ` Checked on ${absoluteTime(box.seen * 1000)}.` : ""}
          </>
        }
        actions={
          service !== null && box.box !== null ? (
            <a href={manageUrl(service, "boxes", box.box)} className={buttonVariants({ variant: "outline", size: "sm" })}>
              Check again
            </a>
          ) : undefined
        }
        footer={
          service !== null ? undefined : (
            <>
              On your computer, run <Code>abox remove NAME</Code> to take a box off the list, and <Code>abox purge NAME</Code> to delete the data kept for it.
            </>
          )
        }
      >
        {box.boxes.length === 0 ? (
          <EmptyState icon={Server} title="This page does not know your boxes">
            Open it with abox web from your computer to see them here.
          </EmptyState>
        ) : (
          <List label="Your boxes">
            {boxesInOrder(box).map(({ name, state, current }) => (
              <Row
                key={name}
                icon={state === "off" ? Unplug : Server}
                className={state === "off" ? "[&_.kit-slot-main>*]:text-muted-foreground" : undefined}
                title={name}
                meta={current ? "This page's box" : undefined}
                status={<StatusBadge tone={STATES[state].tone}>{STATES[state].word}</StatusBadge>}
                actions={
                  <>
                    {kept.includes(name) ? link("purge", name) : null}
                    {current ? null : link("remove", name)}
                  </>
                }
              />
            ))}
          </List>
        )}
      </Section>
      {left.length > 0 ? (
        <Section
          icon={HardDrive}
          title="Data of boxes no longer in the list"
          description="Your computer still keeps their configuration and skills as they were last synced, and your sessions' preferences."
        >
          <List label="Data of boxes no longer in the list">
            {left.map((name) => (
              <Row key={name} icon={HardDrive} title={name} actions={link("purge", name)} />
            ))}
          </List>
        </Section>
      ) : null}
    </ConfigFrame>
  );
}
