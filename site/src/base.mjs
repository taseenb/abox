import config from "../../website/site.config.json" with { type: "json" };

/** The docs' folder on abox's site, where `abox docs` serves them too. Links in the pages are written with it. */
export const BASE = "/docs";

/** The site's address: the website's `siteUrl`, so it is written once. */
export const SITE_URL = config.siteUrl;
