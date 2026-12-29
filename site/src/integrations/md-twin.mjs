import { copyFileSync, mkdirSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { BASE } from "../base.mjs";

// Every page's Markdown twin: src/content/docs/PATH.md (frontmatter kept) is copied next to its HTML, as
// dist/PATH/index.md (dist/index.md for the home page), for people and agents that read Markdown. The dev server has no
// dist/: it serves each twin from its source at the same path, so the footer's link works in `npm run dev` too.
const DOCS = fileURLToPath(new URL("../content/docs/", import.meta.url));

function pages(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? pages(join(dir, e.name)) : e.name.endsWith(".md") ? [join(dir, e.name)] : [],
  );
}

/** The twin's path under dist/ for a page's source path under src/content/docs/. */
export function twinPath(source) {
  const rel = relative(DOCS, source).replace(/\.md$/, "");
  return rel === "index" || rel.endsWith("/index") ? `${rel}.md` : `${rel}/index.md`;
}

export default function mdTwin() {
  return {
    name: "abox-md-twin",
    hooks: {
      "astro:server:setup": ({ server }) => {
        server.middlewares.use((req, res, next) => {
          const path = (req.url ?? "").split("?")[0];
          if (!path.endsWith(".md")) return next();
          const source = pages(DOCS).find((page) => [`/${twinPath(page)}`, `${BASE}/${twinPath(page)}`].includes(path));
          if (source === undefined) return next();
          res.setHeader("Content-Type", "text/markdown; charset=utf-8");
          res.end(readFileSync(source));
        });
      },
      "astro:build:done": ({ dir }) => {
        const out = fileURLToPath(dir);
        for (const source of pages(DOCS)) {
          const target = join(out, twinPath(source));
          mkdirSync(dirname(target), { recursive: true });
          copyFileSync(source, target);
        }
      },
    },
  };
}
