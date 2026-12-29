// The docs' figures, by the name a page's image has: `![what it shows](/docs/art/NAME-light.svg)`. The build writes each as
// stills (theme.mjs), the page shows the still of its theme and width (figures-html.ts), and the player takes over
// those that play (scripts/figures.ts). What they show is brand/atlas/figures.ts's. Pure.
import { DOCS, type Shown } from "../../brand/atlas/figures.ts";

export const FIGURES: Readonly<Record<string, Shown>> = DOCS;

/**
 * Where the narrow still takes the wide one's place (global.css has the same). A page's text is 332 px narrower than its
 * window from 50rem on, beside the sidebar, and a whole box needs 620 px of it for its captions.
 */
export const NARROW = "(max-width: 62rem)";

export const playsOf = (figure: Shown): boolean => figure.speed !== 0;

/** A still's file under /art/. */
export const artOf = (name: string, theme: "light" | "dark", narrow = false): string => `${name}${narrow ? "-narrow" : ""}-${theme}.svg`;
