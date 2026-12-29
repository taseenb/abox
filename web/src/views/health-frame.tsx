import type { ReactNode } from "react";

import { TabbedFrame } from "@/components/settings/frame";
import { KIND_ICONS } from "@/lib/icons";

export const HEALTH_TABS = [
  { to: "/health", label: "Overview" },
  { to: "/health/harnesses", label: "Harnesses" },
  { to: "/health/doctor", label: "Doctor" },
  { to: "/health/audit", label: "Audit trail" },
] as const;

export function HealthFrame({ current, aside, children }: { current: (typeof HEALTH_TABS)[number]["to"]; aside?: ReactNode; children: ReactNode }) {
  return (
    <TabbedFrame icon={KIND_ICONS.health} title="Health" description="Shows whether the box runs as it should: its services, its harnesses, the doctor's checks and the changes made to it." tabs={HEALTH_TABS} current={current} aside={aside}>
      {children}
    </TabbedFrame>
  );
}
