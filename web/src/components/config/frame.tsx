import type { ReactNode } from "react";

import { TabbedFrame } from "@/components/settings/frame";
import { KIND_ICONS } from "@/lib/icons";
import { Alert } from "@/components/ui/alert";
import { absoluteTime } from "@/lib/format";

const TABS = [
  { to: "/config/repos", label: "Repositories" },
  { to: "/config/projects", label: "Projects" },
  { to: "/config/people", label: "People" },
  { to: "/config/extensions", label: "Extensions" },
  { to: "/config/limits", label: "Limits" },
  { to: "/config/prompts", label: "Prompts" },
  { to: "/config/skills", label: "Skills" },
  { to: "/config/editor", label: "Editor" },
  { to: "/config/boxes", label: "Boxes" },
] as const;

export type ConfigTab = (typeof TABS)[number]["to"];

export function ConfigFrame({ current, aside, children }: { current: ConfigTab; aside?: ReactNode; children: ReactNode }) {
  return (
    <TabbedFrame icon={KIND_ICONS.config} title="Configuration" description="What runs and your own sessions work on, who can start runs, and what the agents work with: repositories, projects, people, extensions, limits, prompts and skills." tabs={TABS} current={current} aside={aside}>
      {children}
    </TabbedFrame>
  );
}

export interface Said {
  variant: "info" | "warning";
  text: string;
}

export const SaidNotice = ({ said }: { said: Said | null }) => (said !== null ? <Alert variant={said.variant}>{said.text}</Alert> : null);

export function stampTime(stamp: string): string {
  const m = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})\.(\d{3})Z$/.exec(stamp);
  return m === null ? stamp : absoluteTime(`${m[1]}-${m[2]}-${m[3]}T${m[4]}:${m[5]}:${m[6]}.${m[7]}Z`);
}
