import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

/** The release the status chip names: `VERSION`, with a `-dev` suffix cut off. */
const version = readFileSync(here("../VERSION"), "utf8").trim().replace(/-dev$/, "");

/**
 * The development server renders the page on each request, as `scripts/prerender.mjs` renders it once at the build:
 * React never runs in the browser, so the page is the server's HTML. The enhancement script is the source here,
 * the bundle there.
 */
const renderInDev = (): Plugin => ({
  name: "abox-website-render-in-dev",
  configureServer(server) {
    server.middlewares.use(async (req, res, next) => {
      if (req.url !== "/" && req.url !== "/index.html") return next();
      try {
        const shell = await server.transformIndexHtml("/", readFileSync(here("index.html"), "utf8"));
        const page = (await server.ssrLoadModule("/src/entry-server.tsx")) as { render: () => string; head: (card?: string) => string };
        res.setHeader("Content-Type", "text/html; charset=utf-8");
        res.end(shell.replace("<!--head-->", () => page.head("/social-card.png")).replace("<!--page-->", () => page.render())
          .replace("<!--figures-->", '<script type="module" src="/src/enhance/figures.ts"></script>'));
      } catch (err) {
        server.ssrFixStacktrace(err as Error);
        next(err);
      }
    });
  },
});

export default defineConfig({
  plugins: [react(), tailwindcss(), renderInDev()],
  define: { __ABOX_VERSION__: JSON.stringify(version) },
  // @brand: the brand's shared parts, CSS and fonts. A part under ../brand imports react, which
  // only website/node_modules holds: dedupe resolves it from here.
  resolve: { alias: { "@brand": here("../brand") }, dedupe: ["react", "react-dom"] },
  // The development server serves this folder and ../brand only, and adds no CORS header: another page on loopback
  // reads nothing from it (as web/'s, which must not add one either).
  server: { host: "127.0.0.1", port: 5174, strictPort: true, cors: false, fs: { allow: [here("."), here("../brand")] } },
  preview: { host: "127.0.0.1", port: 4174, strictPort: true },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0, // no data: URIs: every asset is a file the origin check can see
    // the page, and the enhancement script: assets/figures-HASH.js, which the prerender names
    rolldownOptions: { input: { index: here("index.html"), figures: here("src/enhance/figures.ts") } },
  },
});
