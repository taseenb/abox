import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";
import type { Plugin } from "vite";

/**
 * Development proxy only. The web server's Host allow-list and Origin check are NOT loosened for it: the proxy presents
 * itself as the server's own origin (Host through `changeOrigin`, Origin through the hook below). `ABOX_WEB_API` names
 * another web server (`dev/fixture.sh` sets it from `PORT`): a fixture on a free port while 49381 is taken, as by a
 * VM's port forward. Only an http URL on 127.0.0.1 or localhost: the proxy hands it the session.
 */
const API = (() => {
  const target = process.env.ABOX_WEB_API ?? "http://127.0.0.1:49381";
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+$/.test(target)) throw new Error(`ABOX_WEB_API must be http://127.0.0.1:PORT or http://localhost:PORT, not ${target}`);
  return target;
})();

/**
 * Tailwind writes its banner, with its website's URL, into the CSS. A build names no origin but the few of
 * tests/web-dist.test.sh, so the link is replaced (the notice is in THIRD_PARTY_LICENSES.txt).
 */
const bannerWithoutUrl = (): Plugin => ({
  name: "abox-banner-without-url",
  generateBundle(_options, bundle) {
    for (const file of Object.values(bundle)) {
      if (file.type === "asset" && file.fileName.endsWith(".css") && typeof file.source === "string") {
        file.source = file.source.replace("| MIT License | https://tailwindcss.com", "| MIT License | see THIRD_PARTY_LICENSES.txt");
      }
    }
  },
});

export default defineConfig({
  plugins: [react(), tailwindcss(), bannerWithoutUrl()],
  // @golden: the Go types' JSON (cli/testdata/golden), imported by the tests as typed fixtures; not bundled
  // @brand: the brand's parts, CSS, fonts and marks (as website/ has it); a part imports react, which a file
  // under ../brand resolves from here through dedupe, as the extensions' page tests (../extensions/ID/test) resolve
  // their test packages
  resolve: {
    dedupe: ["react", "react-dom", "@testing-library/react", "@testing-library/user-event", "@testing-library/dom"],
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
      "@brand": fileURLToPath(new URL("../brand", import.meta.url)),
      "@golden": fileURLToPath(new URL("../cli/testdata/golden", import.meta.url)),
    },
  },
  server: {
    host: "localhost",
    port: 5173,
    strictPort: true,
    // the extensions' page tests (../extensions/ID/test) are served to vitest from beside the web
    fs: { allow: [fileURLToPath(new URL("..", import.meta.url))] },
    cors: false, // the web server sends no CORS header and the page is same-origin: the dev server must not add one
    proxy: {
      // the extensions' pages and the browser hand-off's form are the web server's own routes too
      "^/(x|handoff)/": { target: API, changeOrigin: true },
      "/api": {
        target: API,
        changeOrigin: true,
        configure: (proxy) => {
          proxy.on("proxyReq", (proxyReq) => {
            if (proxyReq.getHeader("origin") !== undefined) proxyReq.setHeader("origin", API);
          });
        },
      },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0, // no data: URIs in the bundle: every asset is a file the CSP and the origin check can see
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    // the extensions' and the examples' page tests (extensions/ID/test/*.test.tsx, examples/NAME/test/*.test.tsx: the
    // runner's lane takes the .test.ts files there), and the one `abox ext init --page` writes (its golden)
    include: ["src/**/*.test.{ts,tsx}", "boxes/**/*.test.ts", "../extensions/*/test/*.test.tsx", "../examples/*/test/*.test.tsx",
      "../cli/internal/cmds/extcmd/testdata/golden/init-page/test/*.test.tsx"],
    restoreMocks: true,
    unstubGlobals: true,
  },
});
