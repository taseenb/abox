import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { cn } from "@/lib/cn";

/**
 * Rows with fixed slots: a lead icon, the title and its meta, then a status, a value and the actions, each in a column
 * of the list's grid (look/scale.css: a subgrid per row), so they start at the same x in every row and the actions end
 * at the same x. A list is bordered and divided by default; `ordered` makes it an `<ol>`, for rows whose order is the
 * content's, such as a run's trail.
 */
export function List({
  label,
  bordered = true,
  ordered = false,
  className,
  children,
}: {
  label: string;
  bordered?: boolean;
  ordered?: boolean;
  className?: string;
  children: ReactNode;
}) {
  const Tag = ordered ? "ol" : "ul";
  return (
    <Tag aria-label={label} className={cn("kit-list kit-divided min-w-0", bordered && "kit-bordered", className)}>
      {children}
    </Tag>
  );
}

export function Row({
  icon: Icon,
  lead,
  title,
  meta,
  status,
  value,
  actions,
  children,
  className,
}: {
  icon?: LucideIcon | undefined;
  /** instead of an icon: a dot, a mark, a checkbox */
  lead?: ReactNode;
  title: ReactNode;
  meta?: ReactNode;
  status?: ReactNode;
  value?: ReactNode;
  actions?: ReactNode;
  /** under the row, from the title's column to the end: details, a form */
  children?: ReactNode;
  className?: string;
}) {
  const side = status !== undefined || value !== undefined || actions !== undefined;
  return (
    <li className={cn("kit-row", className)}>
      {Icon !== undefined || lead !== undefined ? <span className="kit-slot-lead">{lead ?? (Icon !== undefined ? <Icon aria-hidden="true" className="size-4" /> : null)}</span> : null}
      <div className="kit-slot-main">
        <div className="truncate text-body font-medium text-foreground">{title}</div>
        {meta !== undefined ? <div className="text-meta break-words text-muted-foreground">{meta}</div> : null}
      </div>
      {side ? (
        <div className="kit-slot-side">
          {status !== undefined ? <div className="kit-slot-status">{status}</div> : null}
          {value !== undefined ? <div className="kit-slot-value text-body text-foreground tabular-nums">{value}</div> : null}
          {actions !== undefined ? <div className="kit-slot-actions">{actions}</div> : null}
        </div>
      ) : null}
      {children !== undefined ? <div className="kit-row-detail">{children}</div> : null}
    </li>
  );
}

/** Label and value pairs: one label column per list, as wide as its longest label; bordered and divided by default. */
export function DescriptionList({ label, bordered = true, className, children }: { label?: string; bordered?: boolean; className?: string; children: ReactNode }) {
  return (
    <dl aria-label={label} className={cn("kit-dl kit-divided min-w-0 text-body", bordered && "kit-bordered", className)}>
      {children}
    </dl>
  );
}

export function Description({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <div className="kit-dl-item">
      <dt className="text-meta text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}
