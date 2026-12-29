/**
 * The badge: a box from its corner, a solid cube in a hexagon's outline (`brand/marks/badge.svg`), inline, in
 * `currentColor`, for a small place. With no `label` it is decoration, hidden from screen readers. `box` places it
 * inside another SVG. `brand/parts.test.mjs` holds its shapes equal to the file's.
 */
export function Badge({ className, label, box }: { className?: string; label?: string; box?: { x: number; y: number; size: number } }) {
  const named = label ? { role: "img", "aria-label": label } : { "aria-hidden": true };
  const placed = box ? { x: box.x, y: box.y, width: box.size, height: box.size } : {};
  return (
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" className={join("abox-badge", className)} {...named} {...placed}>
      <path d="M16 2L28.12 9V23L16 30L3.88 23V9Z" fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" />
      <path d="M16 9L22.06 12.5L16 16L9.94 12.5Z" fill="currentColor" />
      <path d="M9.94 12.5L16 16V23L9.94 19.5Z" fill="currentColor" opacity="0.7" />
      <path d="M22.06 12.5L16 16V23L22.06 19.5Z" fill="currentColor" opacity="0.4" />
    </svg>
  );
}

/** The class names, without an empty one. */
export function join(...names: (string | undefined)[]): string {
  return names.filter(Boolean).join(" ");
}
