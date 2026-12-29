import { renderToStaticMarkup } from "react-dom/server";

import { config } from "./config";
import { copy } from "./copy";
import { Missing } from "./missing";
import { Page } from "./page";

/** The page as static HTML: `scripts/prerender.mjs` calls it once at the build, the dev server on each request. */
export function render(): string {
  return renderToStaticMarkup(<Page />);
}

/** The page for an address that the site does not have: 404.html, which GitHub Pages serves. */
export function renderMissing(): string {
  return renderToStaticMarkup(<Missing />);
}

/** Its `<head>`: a title, and never in a search. */
export const missingHead = (): string => `    <title>${escape(`${copy.missing.title} · abox`)}</title>\n    <meta name="robots" content="noindex" />`;

const escape = (text: string) =>
  text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

/**
 * The `<head>`'s words, from `copy.ts`: the title and the description, and with the social card (its path in the site) the
 * page's address and the link preview's tags, whose addresses are whole ones.
 */
export function head(card?: string): string {
  const tags = [
    `<title>${escape(copy.title)}</title>`,
    `<meta name="description" content="${escape(copy.description)}" />`,
  ];
  if (card) {
    tags.push(
      `<link rel="canonical" href="${config.siteUrl}/" />`,
      `<meta property="og:url" content="${config.siteUrl}/" />`,
      `<meta property="og:type" content="website" />`,
      `<meta property="og:title" content="${escape(copy.title)}" />`,
      `<meta property="og:description" content="${escape(copy.description)}" />`,
      `<meta property="og:image" content="${config.siteUrl}${escape(card)}" />`,
      `<meta name="twitter:card" content="summary_large_image" />`,
    );
  }
  return tags.map((t) => `    ${t}`).join("\n");
}
