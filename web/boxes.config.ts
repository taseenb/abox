import { copyFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";

/**
 * The page of all the boxes (boxes/), into the `abox` binary: cli/internal/cmds/webcmd/all.go embeds it and serves it
 * under /all/, with a policy that refuses everything but its own files. No React: the brand's player and one script.
 */
const here = (path: string): string => fileURLToPath(new URL(path, import.meta.url));
const OUT = here("../cli/internal/cmds/webcmd/allpage");

export default defineConfig({
  root: here("./boxes"),
  base: "/all/",
  resolve: { alias: { "@brand": here("../brand") } },
  build: {
    outDir: OUT,
    emptyOutDir: false, // the folder's README is committed
    sourcemap: false,
    assetsInlineLimit: 0,
    modulePreload: false,
    rollupOptions: { output: { entryFileNames: "all.js", assetFileNames: "[name][extname]" } },
  },
  plugins: [
    {
      name: "abox-font-licences",
      closeBundle() {
        for (const one of ["geist", "geist-mono"]) copyFileSync(here(`../brand/fonts/OFL-${one}.txt`), `${OUT}/OFL-${one}.txt`);
      },
    },
  ],
});
