import { beforeEach, describe, expect, it, vi } from "vitest";

import { json } from "@/test-server";

import { api } from "./api";
import { forgetSecret, keepSecret, proofOf } from "./proof";

const SECRET = "s".repeat(43);
const STORED = "abox-web-secret";

/** A server that records each request's proof and answers with `answer`. */
function server(answer: (path: string) => Response = () => json(200, {})) {
  const sent: { path: string; proof: string | undefined; all: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init: RequestInit) => {
      const headers = init.headers as Record<string, string>;
      sent.push({ path, proof: headers["X-Abox-Proof"], all: JSON.stringify([path, headers, init.body]) });
      return answer(path);
    }),
  );
  return sent;
}

describe("the proof of a request", () => {
  beforeEach(() => forgetSecret());

  // runner/test/web-server.test.ts has the same words: the page and the server agree on what a proof covers
  it("is the secret's over the method, the host, the target, its nonce, the page, the mark and the body", async () => {
    const asked = { method: "POST", host: "127.0.0.1:49390", target: "/api/ops/standby.on?x=%27", page: "github", via: "ask", body: '{"a":"\\n é"}' };
    expect(await proofOf(SECRET, "n".repeat(22), asked)).toBe("nnnnnnnnnnnnnnnnnnnnnn.uJVNB3Li03BeY8CDvJwtLd0MRemLCVVZaxOZEctDzSI");
  });

  it("goes with every request after the login, a new one each time, and the secret never does", async () => {
    const sent = server((path) => (path === "/api/login" ? json(200, { ok: true, secret: SECRET }) : json(200, { result: {} })));
    await api.login("g".repeat(43));
    await api.health();
    await api.health();
    await api.op("standby.on");
    await api.logout();
    expect(sent.map(({ path, proof }) => [path, proof !== undefined])).toEqual([
      ["/api/login", false],
      ["/api/health", true],
      ["/api/health", true],
      ["/api/ops/standby.on", true],
      ["/api/logout", true],
    ]);
    expect(new Set(sent.map(({ proof }) => proof)).size).toBe(sent.length);
    expect(sent.filter(({ all }) => all.includes(SECRET))).toEqual([]);
    expect(window.localStorage.getItem(STORED)).toBeNull();
  });

  it("covers a target as the browser writes it", async () => {
    keepSecret(SECRET);
    const sent = server();
    await api.runs({ q: "it's", limit: 5 });
    const { path, proof = "" } = sent[0]!;
    const url = new URL(path, window.location.href);
    const asked = { method: "GET", host: window.location.host, target: url.pathname + url.search, page: "", via: "", body: "" };
    expect(proof).toBe(await proofOf(SECRET, proof.split(".")[0]!, asked));
  });

  it("is made again with another tab's new secret after a 401, and a session that ended is forgotten", async () => {
    keepSecret(SECRET);
    const sent = server(() => {
      if (sent.length > 1) return json(200, {});
      window.localStorage.setItem(STORED, "t".repeat(43));
      return json(401, { error: "not logged in" });
    });
    await api.health();
    expect(sent).toHaveLength(2);

    server(() => json(401, { error: "not logged in" }));
    await expect(api.health()).rejects.toMatchObject({ kind: "unauthorized" });
    expect(window.localStorage.getItem(STORED)).toBeNull();
  });

  it("a login that is refused leaves the session that the tab has", async () => {
    keepSecret(SECRET);
    server(() => json(401, { error: "login failed" }));
    await expect(api.login("g".repeat(43))).rejects.toMatchObject({ kind: "unauthorized" });
    expect(window.localStorage.getItem(STORED)).toBe(SECRET);
  });
});
