import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { ExtIcon } from "@/components/extensions/ext-icon";
import { Page, type PageTab } from "@/components/ui/layout";
import { useExtensions } from "@/lib/config";
import { KIND_ICONS } from "@/lib/icons";
import { settingsTabs, usePages } from "@/lib/settings";

/** A page with tabs (Health, Configuration, Settings): the kit's Page, its actions on the header's right. */
export function TabbedFrame({
  icon,
  title,
  description,
  tabs,
  current,
  aside,
  children,
}: {
  icon: LucideIcon;
  title: string;
  description?: ReactNode;
  tabs: ReadonlyArray<PageTab>;
  current: string;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Page icon={icon} title={title} description={description} actions={aside} tabs={tabs} current={current}>
      {children}
    </Page>
  );
}

/** Settings: an extension's page's tab shows its icon from ext.list, once the list answers and when it has one. */
export function SettingsFrame({ current, aside, children }: { current: string; aside?: ReactNode; children: ReactNode }) {
  const { pages } = usePages();
  const icons = new Map((useExtensions().data?.extensions ?? []).map((ext) => [`/settings/x/${ext.id}`, ext.icon]));
  const tabs = settingsTabs(pages).map((tab): PageTab => {
    const icon = icons.get(tab.to);
    return icon !== undefined ? { ...tab, icon: <ExtIcon src={icon} size={16} /> } : tab;
  });
  return (
    <TabbedFrame icon={KIND_ICONS.settings} title="Settings" description="The providers and credentials the box uses, and the models its agents run on." tabs={tabs} current={current} aside={aside}>
      {children}
    </TabbedFrame>
  );
}
