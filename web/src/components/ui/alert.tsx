import { cva, type VariantProps } from "class-variance-authority";
import { CircleAlert, Info, TriangleAlert } from "lucide-react";
import type { HTMLAttributes, ReactNode } from "react";

import { cn } from "@/lib/cn";

const alertVariants = cva("flex gap-3 rounded-xl border px-4 py-3 text-body", {
  variants: {
    variant: {
      info: "border-line bg-card",
      warning: "border-warning/25 bg-warning/[0.05]",
      danger: "border-destructive/30 bg-destructive/[0.05]",
    },
  },
  defaultVariants: { variant: "info" },
});
const ICONS = { info: Info, warning: TriangleAlert, danger: CircleAlert } as const;
const TONE = { info: "text-info", warning: "text-warning", danger: "text-destructive" } as const;

export interface AlertProps extends Omit<HTMLAttributes<HTMLDivElement>, "title">, VariantProps<typeof alertVariants> {
  title?: ReactNode;
}

/** Warnings and errors are announced, info is not. */
export function Alert({ className, variant = "info", title, children, ...props }: AlertProps) {
  const kind = variant ?? "info";
  const Icon = ICONS[kind];
  return (
    <div role={kind === "info" ? "status" : "alert"} className={cn(alertVariants({ variant }), className)} {...props}>
      <Icon aria-hidden="true" className={cn("mt-0.5 size-4 shrink-0", TONE[kind])} />
      <div className="min-w-0 space-y-1">
        {title !== undefined ? <p className="font-medium">{title}</p> : null}
        <div className="text-muted-foreground [&_code]:text-foreground">{children}</div>
      </div>
    </div>
  );
}
