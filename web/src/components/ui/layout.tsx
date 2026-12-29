import type { LucideIcon } from "lucide-react";
import { useId, type HTMLAttributes, type KeyboardEvent, type ReactNode } from "react";

import { cn } from "@/lib/cn";
import { Link } from "@/lib/router";

/**
 * The page's structure: a page header (icon, title, description, actions, the page's tabs), sections with
 * a header of their own, and the stacks and grids between them. Sizes come from the scale (look/scale.css).
 */

export interface PageTab {
  to: string;
  label: string;
  /** Drawn before the label, as decoration (an extension's icon on its Settings tab). */
  icon?: ReactNode;
}

export function PageHeader({
  icon: Icon,
  title,
  description,
  actions,
}: {
  icon: LucideIcon;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 flex-1 basis-72 items-start gap-3">
        <span aria-hidden="true" className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg border bg-card text-muted-foreground">
          <Icon className="size-4" />
        </span>
        <div className="min-w-0 space-y-0.5">
          <h1 className="text-page font-semibold tracking-tight">{title}</h1>
          {description !== undefined ? <p className="max-w-3xl text-meta text-muted-foreground">{description}</p> : null}
        </div>
      </div>
      {actions !== undefined ? <div className="flex flex-wrap items-end gap-2">{actions}</div> : null}
    </div>
  );
}

const TAB = "-mb-px border-b-2 px-3 py-2 text-meta font-medium whitespace-nowrap transition-colors";
const tabLook = (on: boolean): string => cn(TAB, on ? "border-foreground text-foreground" : "border-transparent text-muted-foreground hover:text-foreground");

/** The page's tabs when each is a route of its own (Health's overview, doctor, audit trail). */
export function PageTabs({ label, tabs, current }: { label: string; tabs: ReadonlyArray<PageTab>; current: string }) {
  return (
    <nav aria-label={label} className="flex gap-1 overflow-x-auto border-b">
      {tabs.map((tab) => (
        <Link
          key={tab.to}
          to={tab.to}
          aria-current={tab.to === current ? "page" : undefined}
          className={cn(tabLook(tab.to === current), tab.icon !== undefined && "flex items-center gap-2")}
        >
          {tab.icon}
          {tab.label}
        </Link>
      ))}
    </nav>
  );
}

export interface ViewTab<T extends string> {
  id: T;
  label: string;
}

/**
 * Tabs inside a page, for views that are not routes (the journal or the files; yours or the deployed copy): the look
 * of the page's tabs, a tab list's keys (the arrows and Home/End move and select, one tab in the Tab order).
 */
export function ViewTabs<T extends string>({
  label,
  tabs,
  current,
  onSelect,
  className,
}: {
  label: string;
  tabs: ReadonlyArray<ViewTab<T>>;
  current: T;
  onSelect: (id: T) => void;
  className?: string;
}) {
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const at = tabs.findIndex((tab) => tab.id === current);
    const to = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }[event.key];
    if (to === undefined || tabs.length === 0) return;
    event.preventDefault();
    const index = (to + tabs.length) % tabs.length;
    const next = tabs[index];
    if (next === undefined) return;
    onSelect(next.id);
    event.currentTarget.querySelectorAll<HTMLButtonElement>("[role=tab]")[index]?.focus();
  };
  return (
    <div role="tablist" aria-label={label} onKeyDown={move} className={cn("flex gap-1 overflow-x-auto border-b", className)}>
      {tabs.map((tab) => (
        <button
          key={tab.id}
          type="button"
          role="tab"
          aria-selected={tab.id === current}
          tabIndex={tab.id === current ? 0 : -1}
          onClick={() => onSelect(tab.id)}
          className={tabLook(tab.id === current)}
        >
          {tab.label}
        </button>
      ))}
    </div>
  );
}

/** A page: its header, its tabs when it has some, then its sections, 24 px apart. */
export function Page({
  icon,
  title,
  description,
  actions,
  tabs,
  current,
  children,
}: {
  icon: LucideIcon;
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  tabs?: ReadonlyArray<PageTab> | undefined;
  current?: string | undefined;
  children: ReactNode;
}) {
  return (
    <div className="space-y-6">
      <div className="space-y-4">
        <PageHeader icon={icon} title={title} description={description} actions={actions} />
        {tabs !== undefined ? <PageTabs label={title} tabs={tabs} current={current ?? ""} /> : null}
      </div>
      {children}
    </div>
  );
}

/**
 * A section: a header (icon, title, description, actions), its body (usually one bordered list), a footer note.
 * `boxed` puts the body in a bordered surface with padding (a chart, a form).
 */
export function Section({
  icon: Icon,
  lead,
  title,
  description,
  actions,
  footer,
  boxed = false,
  level = 2,
  className,
  children,
}: {
  icon?: LucideIcon | undefined;
  /** instead of the icon: an image, as an extension's page heads with its icon */
  lead?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  footer?: ReactNode;
  boxed?: boolean;
  level?: 2 | 3;
  className?: string;
  children?: ReactNode;
}) {
  const id = useId();
  const Heading = level === 2 ? "h2" : "h3";
  return (
    <section aria-labelledby={id} className={cn("min-w-0 space-y-3", className)}>
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 flex-1 basis-72 items-start gap-2">
          {lead !== undefined ? <span className="me-1 shrink-0">{lead}</span> : (Icon !== undefined ? <Icon aria-hidden="true" className="mt-1 size-4 shrink-0 text-muted-foreground" /> : null)}
          <div className="min-w-0">
            <Heading id={id} className="text-title font-semibold">
              {title}
            </Heading>
            {description !== undefined ? <p className="max-w-3xl text-meta text-muted-foreground">{description}</p> : null}
          </div>
        </div>
        {actions !== undefined ? <div className="flex max-w-full shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
      {children !== undefined ? boxed ? <Surface className="p-4">{children}</Surface> : children : null}
      {footer !== undefined ? <p className="text-label text-muted-foreground">{footer}</p> : null}
    </section>
  );
}

/** A bordered surface: the ground of a list, a description list, a chart or a form. */
export function Surface({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("kit-bordered min-w-0", className)} {...props} />;
}

const GAPS = { 1: "gap-1", 2: "gap-2", 3: "gap-3", 4: "gap-4", 6: "gap-6", 8: "gap-8" } as const;
type Gap = keyof typeof GAPS;

export function Stack({ gap = 4, className, ...props }: { gap?: Gap } & HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex min-w-0 flex-col", GAPS[gap], className)} {...props} />;
}

export function Inline({ gap = 2, className, ...props }: { gap?: Gap } & HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex min-w-0 flex-wrap items-center", GAPS[gap], className)} {...props} />;
}

/** Columns that fold on a narrow screen: 2 from md, 3 from xl, 4 (stats: two on a phone) from xl. */
const COLUMNS = {
  1: "grid-cols-1",
  2: "grid-cols-1 md:grid-cols-2",
  3: "grid-cols-1 md:grid-cols-2 xl:grid-cols-3",
  4: "grid-cols-2 xl:grid-cols-4",
} as const;

export function Grid({ cols = 2, gap = 4, className, ...props }: { cols?: keyof typeof COLUMNS; gap?: Gap } & HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("grid min-w-0", COLUMNS[cols], GAPS[gap], className)} {...props} />;
}
