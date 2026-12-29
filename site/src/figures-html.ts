// A page's figures as HTML. The Markdown has one plain image for each, so its Markdown copy and llms.txt stay clean; the
// page has the still of both themes and, where there is one, of a phone (global.css shows the theme's). `not-content` keeps
// Starlight's own spacing out of a figure's parts.
import type { Size } from "../../brand/atlas/figures.ts";
import { BASE } from "./base.mjs";
import { artOf, FIGURES, NARROW, playsOf } from "./figures.ts";

/** The page's HTML with its figures in place, and whether one of them plays. */
export function withFigures(html: string): { html: string; plays: boolean } {
  let plays = false;
  const placed = html.replace(/<img\b[^>]*\bsrc="\/docs\/art\/([^"]*)"[^>]*>/g, (img, file: string) => {
    const name = file.replace(/-light\.svg$/, "");
    const figure = FIGURES[name];
    if (!figure || file !== artOf(name, "light")) throw new Error(`site: a page shows ${BASE}/art/${file}, which is no figure of src/figures.ts`);
    const alt = /\balt="([^"]*)"/.exec(img)?.[1]?.trim();
    if (!alt) throw new Error(`site: the figure ${name} has no description`);
    plays ||= playsOf(figure);
    const { wide, narrow } = figure.sizes;
    const size = ([w, h]: Size): string => `width="${w}" height="${h}"`;
    const picture = (theme: "light" | "dark"): string =>
      `<picture class="figure-${theme}">${narrow ? `<source media="${NARROW}" srcset="${BASE}/art/${artOf(name, theme, true)}" ${size(narrow)}>` : ""}` +
      `<img src="${BASE}/art/${artOf(name, theme)}" ${size(wide)} alt="${alt}" loading="lazy" decoding="async"></picture>`;
    return `<span class="atlas figure not-content"${playsOf(figure) ? ` data-plays="${name}"` : ""}>${picture("light")}${picture("dark")}</span>`;
  });
  return { html: placed, plays };
}
