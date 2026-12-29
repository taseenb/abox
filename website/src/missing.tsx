import { Wordmark } from "@brand/parts/wordmark";

import { docsLink } from "./config";
import { copy } from "./copy";
import { Button } from "./parts/text";

/** The page for an address that the site does not have: the wordmark, what happened, and the two ways on. */
export function Missing() {
  const { missing } = copy;
  return (
    <main className="wrap flex min-h-screen flex-col items-start justify-center gap-6 py-16">
      <a href="/" aria-label={copy.home} className="text-ink">
        <Wordmark className="h-7 w-auto" />
      </a>
      <h1 className="text-balance text-4xl font-medium tracking-tight text-ink">{missing.title}</h1>
      <p className="text-muted">{missing.text}</p>
      <p className="flex flex-wrap gap-3">
        <Button kind="main" href="/">{missing.home}</Button>
        <Button kind="outline" href={docsLink}>{missing.docs}</Button>
      </p>
    </main>
  );
}
