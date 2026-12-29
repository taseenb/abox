import raw from "../site.config.json";

/** A menu item: its label and its URL. `Docs` is the other part of the site (`scripts/site.sh` joins them). */
export interface MenuItem {
  label: string;
  href: string;
}

/** `site.config.json`: the values that may change without a change of the page. */
export const config = raw as {
  menu: MenuItem[];
  status: { show: boolean; label: string };
  quickstart: { clientInstall: boolean };
  harnessNames: Record<string, string>;
  /** The site's address, with no slash at its end. The docs' build reads it too (`site/src/base.mjs`). */
  siteUrl: string;
};

/** Where "Read the docs" goes: the menu's `Docs`. */
export const docsLink = config.menu.find((item) => item.label === "Docs")?.href ?? "/docs/";

/** The release, from `VERSION` with a `-dev` cut off (a `define` of `vite.config.ts`). */
export const release = __ABOX_VERSION__;

/** The status chip: the label and the release. */
export const status = `${config.status.label} · ${release}`;
