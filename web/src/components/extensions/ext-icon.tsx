import { KIND_ICONS } from "@/lib/icons";
import { cn } from "@/lib/cn";

/** The data URL every icon comes as (ext.IconURL): a PNG only, so nothing else is ever drawn from an answer. */
const PNG_DATA = "data:image/png;base64,";

const SIZES = { 16: "size-4", 32: "size-8", 40: "size-10", 48: "size-12" } as const;
/** The fallback tile's corners, as an icon's tile has them (a radius near a fifth of its side). */
const CORNERS = { 16: "rounded-sm", 32: "rounded-lg", 40: "rounded-lg", 48: "rounded-xl" } as const;
/**
 * The edge an icon takes in the light theme, where a white tile would melt into the page: a ring on the image's
 * corners. The PNG's tile is inset in its canvas (8 of 256, radius 56), so the ring's radius is near a quarter of the
 * side: the brand's frame radius (4 px) from 32 px up, its control radius at 16 px.
 */
const EDGE = { 16: "rounded-sm", 32: "rounded-2xl", 40: "rounded-2xl", 48: "rounded-2xl" } as const;

/**
 * An extension's icon: its 256 × 256 PNG, as ext.list or a consent carries it, drawn at `size` pixels and left out of
 * the accessible name (its name is beside it), with a thin edge in the light theme. Without one, or for anything but a
 * PNG data URL, the kind's icon on a tile of the same size.
 */
export function ExtIcon({ src, size, className }: { src: string | undefined; size: keyof typeof SIZES; className?: string }) {
  if (src === undefined || !src.startsWith(PNG_DATA)) {
    const Kind = KIND_ICONS.extension;
    return (
      <span aria-hidden="true" className={cn("inline-flex shrink-0 items-center justify-center bg-muted text-muted-foreground", SIZES[size], CORNERS[size], className)}>
        <Kind className="size-1/2" />
      </span>
    );
  }
  return <img src={src} alt="" width={size} height={size} draggable={false} className={cn("shrink-0 ring-1 ring-border dark:ring-0", SIZES[size], EDGE[size], className)} />;
}
