import { Fragment } from "react";

import { Wordmark } from "@brand/parts/wordmark";

import { config, status } from "../config";
import { copy } from "../copy";
import { MenuLinks } from "./header";
import { RichText } from "./text";

/** The fonts' families, each linking its licence: "A, B and C". */
function Families() {
  const { families } = copy.footer.fonts;
  return (
    <>
      {families.map((f, i) => (
        <Fragment key={f.name}>
          {i === 0 ? "" : i === families.length - 1 ? " and " : ", "}
          <a href={f.licence}>{f.name}</a>
        </Fragment>
      ))}
    </>
  );
}

/**
 * The footer: the wordmark and the tagline, the menu again, the note that the docs ship with
 * abox too, the status line (the hero chip's label and release, when shown, then
 * the copy's line), the fonts' licences, and last the footnote on the harnesses' names.
 */
export function Footer() {
  const { footer } = copy;
  return (
    <footer className="mt-16 border-t border-line">
      <div className="wrap grid gap-8 py-12 md:grid-cols-2 md:py-16">
        <div>
          <p className="flex flex-wrap items-center gap-x-3 gap-y-2 text-ink">
            <Wordmark className="h-6 w-auto" />
            <span className="text-muted">{footer.tagline}</span>
          </p>
          <p className="mt-6 text-muted">
            <RichText text={footer.docs} />
          </p>
        </div>
        <nav aria-label={copy.nav.footer} className="md:justify-self-end">
          <MenuLinks />
        </nav>
        <div className="space-y-2 text-[14px] text-muted md:col-span-2">
          <p>{config.status.show ? `${status}. ${footer.status}` : footer.status}</p>
          <p>
            {footer.fonts.before}
            <Families />
            {footer.fonts.after}
          </p>
        </div>
        <p className="border-t border-line pt-6 text-[13px] text-muted md:col-span-2">{footer.footnote}</p>
      </div>
    </footer>
  );
}
