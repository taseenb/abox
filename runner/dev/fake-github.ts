import { createServer, type Server } from "node:http";

/**
 * Development only: the fixture's stand-in for github.com in the App's browser hand-off. The box's form page posts the
 * manifest here; this answers a page with one link, as GitHub's "Create GitHub App" button, back to the box's callback
 * with a made-up code and the flow's state.
 */

const escapeHtml = (text: string): string => text.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c] ?? c);

export function startFakeGitHub(port: number, origin: string, state: () => string | null): Server {
  const server = createServer((req, res) => {
    req.resume();
    const url = new URL(req.url ?? "/", `http://${req.headers.host ?? "127.0.0.1"}`);
    const asked = url.searchParams.get("state");
    if (req.method !== "POST" || !url.pathname.endsWith("/settings/apps/new") || asked === null || asked !== state()) {
      res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
      res.end("not a hand-off begun on the fixture box\n");
      return;
    }
    const back = `${origin}/api/handoff/callback?code=fixture-code&state=${asked}`;
    const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Fake GitHub</title></head><body style="font-family: system-ui; margin: 3rem">
<h1>Fake GitHub: create the App</h1><p>The fixture's stand-in for github.com: nothing is created.</p>
<p><a href="${escapeHtml(back)}">Create GitHub App</a></p></body></html>`;
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8", "Content-Length": Buffer.byteLength(html) });
    res.end(html);
  });
  server.listen(port, "127.0.0.1");
  return server;
}
