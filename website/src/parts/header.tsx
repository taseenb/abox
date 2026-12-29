import { Badge } from "@brand/parts/badge";
import { Wordmark } from "@brand/parts/wordmark";

import { config } from "../config";
import { copy } from "../copy";

/** The menu's links (`site.config.json`), in a row or a column. */
export function MenuLinks({ column = false }: { column?: boolean }) {
  return (
    <ul className={column ? "flex flex-col" : "flex flex-wrap gap-1"}>
      {config.menu.map((item) => (
        <li key={item.label}>
          <a href={item.href} className="block rounded-control px-3 py-2 text-muted no-underline hover:text-ink">
            {item.label}
          </a>
        </li>
      ))}
    </ul>
  );
}

/**
 * The theme's toggle. Hidden in the HTML: `public/site.js` shows it and cycles system, light,
 * dark, naming the state from these labels. Without JavaScript the page follows the system and shows no dead button.
 */
export function ThemeToggle() {
  return (
    <button type="button" hidden data-theme-toggle data-label-system={copy.theme.system}
      data-label-light={copy.theme.light} data-label-dark={copy.theme.dark}
      className="rounded-control border border-line px-3 py-1.5 font-mono text-[13px] text-muted hover:text-ink">
      {copy.theme.system}
    </button>
  );
}

/** The small-screen menu: a `<details>`, so it opens without JavaScript; `site.js` closes it on Escape or a link. */
export function Menu() {
  return (
    <details data-menu className="relative md:hidden">
      <summary className="cursor-pointer list-none rounded-control border border-line px-3 py-1.5 text-muted hover:text-ink [&::-webkit-details-marker]:hidden">
        {copy.menu}
      </summary>
      <nav aria-label={copy.nav.main} className="absolute right-0 top-full mt-2 min-w-40 rounded-panel border border-line bg-surface p-1">
        <MenuLinks column />
      </nav>
    </details>
  );
}

/** The header: the badge and the wordmark, the menu, the toggle. Sticky; `site.js` draws its hairline once the page scrolls. */
export function Header() {
  return (
    <header data-header className="sticky top-0 z-10 border-b border-transparent bg-bg data-[scrolled]:border-line">
      <div className="wrap flex h-16 items-center justify-between gap-4">
        <a href="#top" aria-label={copy.home} className="flex items-center gap-2.5 text-ink">
          <Badge className="size-7" />
          <Wordmark className="h-6 w-auto" />
        </a>
        <div className="flex items-center gap-2">
          <nav aria-label={copy.nav.main} className="hidden md:block">
            <MenuLinks />
          </nav>
          <ThemeToggle />
          <Menu />
        </div>
      </div>
    </header>
  );
}
