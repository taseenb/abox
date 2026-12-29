import { cva, type VariantProps } from "class-variance-authority";
import type { ComponentProps } from "react";

import { cn } from "@/lib/cn";

export const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-lg text-meta font-medium whitespace-nowrap transition-[background-color,border-color,color,box-shadow,transform] duration-150 active:translate-y-px disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground shadow-xs hover:bg-primary/85",
        outline: "border border-input bg-card text-foreground shadow-xs hover:border-foreground/45 hover:bg-raised",
        ghost: "text-muted-foreground hover:bg-raised hover:text-foreground",
        danger: "border border-destructive/45 bg-card text-destructive shadow-xs hover:bg-destructive/10",
        // a toggle (aria-pressed), off and pressed: never solid ink, which is the main button's, one thing per view
        toggle: "border border-input bg-card text-muted-foreground shadow-xs hover:bg-raised hover:text-foreground",
        pressed: "border border-input bg-raised text-foreground shadow-xs hover:border-foreground/45",
      },
      size: { default: "h-9 px-3.5", sm: "h-8 px-3", xs: "h-7 px-2.5 [&_svg]:size-3.5", icon: "size-9", "icon-sm": "size-8", "icon-xs": "size-7 [&_svg]:size-3.5" },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export interface ButtonProps extends ComponentProps<"button">, VariantProps<typeof buttonVariants> {}

export function Button({ className, variant, size, type = "button", ...props }: ButtonProps) {
  return <button type={type} className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
