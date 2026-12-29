import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { pagesOf } from "../src/extensions.js";
import { CSP, PAGE_CSP } from "../src/web/http.js";
import { startWeb, type Harness } from "./web-server.js";

// An extension's page: its files under {Etc}/pages/<id>, served at /x/<id>/ with no session, sandboxed (an opaque
// origin, no fetch), framed by the UI alone; /api/meta lists the pages from the extensions' summary.

async function withWeb(work: (h: Harness) => Promise<void>): Promise<void> {
  const h = await startWeb();
  try {
    await work(h);
  } finally {
    await h.stop();
  }
}

test("a page's files are served with no cookie, sandboxed, framed by the UI only", () =>
  withWeb(async (h) => {
    assert.equal(PAGE_CSP, "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'none'; form-action 'none'; frame-ancestors 'self'; base-uri 'none'");
    for (const path of ["/x/hello/", "/x/hello/index.html", "/x/hello/app.js"]) {
      const res = await h.get(path);
      assert.equal(res.status, 200, path);
      assert.equal(res.headers["content-security-policy"], PAGE_CSP, path);
      assert.equal(res.headers["x-frame-options"], "SAMEORIGIN", path);
      assert.equal(res.headers["x-content-type-options"], "nosniff");
      assert.equal(res.headers["cache-control"], "no-cache");
      assert.equal(res.headers["set-cookie"], undefined);
    }
    assert.match((await h.get("/x/hello/")).text, /<title>hello<\/title>/);
    assert.equal((await h.get("/x/hello/app.js")).headers["content-type"], "text/javascript; charset=utf-8");
    assert.equal((await h.send("HEAD", "/x/hello/index.html")).status, 200);
    assert.equal((await h.post("/x/hello/index.html", {})).status, 405);
    // the UI's own answers keep their CSP and DENY
    const ui = await h.get("/settings");
    assert.deepEqual([ui.headers["content-security-policy"], ui.headers["x-frame-options"]], [CSP, "DENY"]);
  }));

test("a page's route serves nothing else: no escape, no dotfile, no link out, no client route, no other id", () =>
  withWeb(async (h) => {
    for (const path of [
      "/x/hello/..%2f..%2fsecret.txt",
      "/x/hello/%2e%2e/%2e%2e/secret.txt",
      "/x/hello/.hidden.txt",
      "/x/hello/link.txt",
      "/x/hello/nowhere",
      "/x/hello/missing.js",
      "/x/nothing/index.html",
      "/x/Hello/index.html",
    ]) {
      const res = await h.get(path);
      assert.ok(res.status === 404 || res.status === 400, `${path}: ${res.status}`);
      assert.ok(!res.text.includes(h.secret) && !res.text.includes("not served"), path);
      // a dot-segment the URL parser resolves leaves /x/ before the route: the UI's static files answer it
      if (new URL(path, "http://h").pathname.startsWith("/x/hello/")) assert.equal(res.headers["content-security-policy"], PAGE_CSP, `${path}: a refusal keeps the sandbox`);
    }
  }));

test("/api/meta lists the extensions' pages from their summary, with a session only", () =>
  withWeb(async (h) => {
    assert.equal((await h.get("/api/meta")).status, 401);
    const cookie = await h.login();
    const meta = (await h.get("/api/meta", { cookie })).json();
    assert.deepEqual(meta.pages, [{ id: "hello", title: "Hello", ops: ["ext.status"] }]);
  }));

test("the summary's pages: an entry that is not a page is skipped, no summary is none", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-pages-"));
  try {
    const path = join(dir, "extensions.json");
    assert.deepEqual(pagesOf(path), []);
    writeFileSync(
      path,
      JSON.stringify({
        extensions: {
          zed: { page: { title: "Z", ops: [] } },
          alpha: { page: { title: "A", ops: ["auth.status"] } },
          "Bad-Id": { page: { title: "B", ops: [] } },
          notitle: { page: { ops: [] } },
          badops: { page: { title: "C", ops: [1] } },
          plain: {},
        },
      }),
    );
    assert.deepEqual(pagesOf(path), [
      { id: "alpha", title: "A", ops: ["auth.status"] },
      { id: "zed", title: "Z", ops: [] },
    ]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// a placed .ts is JavaScript (the engine stripped it), served as such; the page is an opaque origin, so its
// module scripts (the one-script page's page.js, an import of ./view.ts) are CORS fetches with Origin: null, answered
// for that origin only. The shell abox writes for a one-script page loads only the page's own files (no inline script
// or style), so the page CSP admits it.
test("a page's .ts is JavaScript, its module scripts load from the opaque origin, and the shell fits the CSP", () =>
  withWeb(async (h) => {
    writeFileSync(join(h.pagesDir, "hello", "view.ts"), "export const n = 1;");
    const ts = await h.get("/x/hello/view.ts", { headers: { origin: "null", "sec-fetch-dest": "script" } });
    assert.equal(ts.status, 200);
    assert.equal(ts.headers["content-type"], "text/javascript; charset=utf-8");
    assert.equal(ts.headers["access-control-allow-origin"], "null");
    assert.equal(ts.headers.vary, "Origin, Sec-Fetch-Dest");
    assert.equal(ts.headers["content-security-policy"], PAGE_CSP);
    // the opaque origin's fetch() of a page file (not a module script) is not answered for it
    const fetched = await h.get("/x/hello/view.ts", { headers: { origin: "null", "sec-fetch-dest": "empty" } });
    assert.equal(fetched.headers["access-control-allow-origin"], undefined);
    assert.equal(fetched.headers.vary, "Origin, Sec-Fetch-Dest");
    assert.equal((await h.get("/x/hello/view.ts", { headers: { origin: "null" } })).headers["access-control-allow-origin"], undefined);
    const other = await h.get("/x/hello/view.ts", { headers: { origin: "https://elsewhere.example", "sec-fetch-dest": "script" } });
    assert.equal(other.headers["access-control-allow-origin"], undefined);
    assert.equal((await h.get("/x/hello/view.ts")).headers["access-control-allow-origin"], undefined);

    const shell = readFileSync(new URL("../../cli/internal/ext/authoring/page/shell.html", import.meta.url), "utf8");
    const scripts = [...shell.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/g)];
    assert.deepEqual(scripts.map((s) => [s[1]?.trim(), s[2]]), [['src="/kit/abox.js"', ""], ['type="module" src="page.js"', ""]]);
    assert.doesNotMatch(shell, /<style|style=|on[a-z]+=|javascript:/i);
    assert.deepEqual([...shell.matchAll(/(?:href|src)="([^"]+)"/g)].map((m) => m[1]), ["/kit/abox.css", "/kit/abox.js", "page.js"]);
    assert.match(shell, /<main id="page"><\/main>/);
  }));
