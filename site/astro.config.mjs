import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import tailwindcss from "@tailwindcss/vite";
import starlightLinksValidator from "starlight-links-validator";
import starlightLlmsTxt from "starlight-llms-txt";
import { BASE, SITE_URL } from "./src/base.mjs";
import mdTwin from "./src/integrations/md-twin.mjs";
import { expressiveCode } from "./src/code-theme.mjs";
import { writeTheme } from "./src/theme.mjs";

const section = (label, directory) => ({ label, items: [{ autogenerate: { directory } }] });

export default defineConfig({
  // The docs are a folder of abox's site, and `abox docs` serves the same build at the same path on loopback. The host
  // reaches only the canonical links, the sitemap and llms.txt.
  site: SITE_URL,
  base: BASE,
  // the figures come from brand/, outside this folder: the dev server may read them
  vite: { plugins: [tailwindcss()], server: { fs: { allow: [".."] } } },
  integrations: [
    starlight({
      title: "abox",
      // the site has one page for an address that it does not have, the website's (website/src/missing.tsx)
      disable404Route: true,
      // the wordmark, in each theme's fixed colours (Starlight draws the logo as an <img>); the favicon is the badge.
      // Both are copies of brand/marks/gen/ that writeTheme() makes at each build.
      logo: { light: "./src/wordmark-light.svg", dark: "./src/wordmark-dark.svg", alt: "abox", replacesTitle: true },
      favicon: "/favicon.svg",
      components: { SiteTitle: "./src/components/SiteTitle.astro", Footer: "./src/components/Footer.astro", MarkdownContent: "./src/components/MarkdownContent.astro" },
      expressiveCode,
      plugins: [starlightLinksValidator(), starlightLlmsTxt()],
      customCss: ["./src/styles/global.css", ...writeTheme()],
      sidebar: [
        section("Get started", "get-started"),
        section("Installation", "installation"),
        section("Security", "security"),
        section("How-to", "how-to"),
        section("CLI commands", "reference/cli"),
        section("Official extensions", "reference/extensions"),
        {
          label: "Extensions guide",
          items: [{ autogenerate: { directory: "guide" } }, { label: "extension.json, key by key", link: "/reference/manifest/" }],
        },
        section("Tutorial", "tutorial"),
      ],
    }),
    mdTwin(),
  ],
});
