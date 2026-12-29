// site-serve.mjs DIR PORT: DIR on http://127.0.0.1:PORT as GitHub Pages serves it: a folder's index.html, a folder without its
// last slash sent to it, and 404.html for what is not there. For scripts/site.sh preview and its test; port 0 takes a free one.
import { createReadStream, existsSync, realpathSync, statSync } from "node:fs";
import { createServer } from "node:http";
import { extname, join, sep } from "node:path";

const TYPES = {
  ".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".json": "application/json",
  ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2", ".xml": "application/xml", ".txt": "text/plain; charset=utf-8",
  ".md": "text/markdown; charset=utf-8", ".wasm": "application/wasm",
};
const root = realpathSync(process.argv[2]);
const isFile = (path) => existsSync(path) && statSync(path).isFile();

const server = createServer((req, res) => {
  const send = (code, file) => {
    res.writeHead(code, { "Content-Type": TYPES[extname(file)] ?? "application/octet-stream", "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff" });
    if (req.method === "HEAD") res.end();
    else createReadStream(file).on("error", () => res.destroy()).pipe(res);
  };
  if (req.method !== "GET" && req.method !== "HEAD") return void res.writeHead(405, { Allow: "GET, HEAD" }).end();
  let path;
  try {
    path = decodeURIComponent(new URL(req.url, "http://127.0.0.1").pathname);
  } catch {
    return void res.writeHead(400).end();
  }
  const file = join(root, path);
  const inside = file === root || file.startsWith(root + sep);
  if (inside && !path.endsWith("/") && existsSync(file) && statSync(file).isDirectory()) return void res.writeHead(301, { Location: `${path}/` }).end();
  const found = path.endsWith("/") ? join(file, "index.html") : file;
  if (inside && isFile(found)) return send(200, found);
  if (isFile(join(root, "404.html"))) return send(404, join(root, "404.html"));
  res.writeHead(404).end();
});
server.on("error", (error) => {
  console.error(error.code === "EADDRINUSE" ? `site-serve: another program has port ${process.argv[3]}. Name another one: scripts/site.sh preview PORT` : String(error));
  process.exit(1);
});
server.listen(Number(process.argv[3]), "127.0.0.1", () => console.log(`http://127.0.0.1:${server.address().port}/`));
