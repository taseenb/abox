// The stills of the page's figures, drawn at the build. A drawing is a file for each theme, because an SVG in an <img>
// does not follow the page's theme toggle. Its captions are text in the page: they take the page's font and theme, and
// can be selected and read aloud. Not for the browser. Relative imports: Node reads it too.
import { type Palette, pictureOf, still, svgOf } from "../../brand/atlas/index.ts";
import { type At, type FigureName, FIGURES } from "./figures.ts";

export const THEMES = ["light", "dark"] as const;
export type Theme = (typeof THEMES)[number];
type Size = readonly [number, number];

/** Where the drawing of a figure is in the site. */
export const pathOf = (name: FigureName, at: At, theme: Theme): string => `/figures/${name}-${at}-${theme}.svg`;

export const sizesOf = (name: FigureName): [At, Size][] => Object.entries(FIGURES[name].sizes) as [At, Size][];

export interface Drawn {
  /** The drawing with no caption, as a file in a theme's colours. */
  file(palette: Palette): string;
  /** The captions as SVG elements. */
  captions: string;
}

/** A figure's still at a size: the player's first frame. */
export function draw(name: FigureName, [width, height]: Size): Drawn {
  const { scene, projection } = pictureOf(FIGURES[name], width, height);
  const { drawing, captions, styles } = still(scene, projection);
  return { file: (palette) => svgOf({ body: drawing, styles }, projection, palette, "abox"), captions };
}
