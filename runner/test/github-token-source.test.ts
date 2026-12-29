// The github extension's token source asked anew by each API and git call, with the core's Git (runner/src/git.js) over
// GitHub's repo host: a pairing of the extension and the core, so a core test (the extension's own tests are
// extensions/github/test/).
import { test } from "node:test";
import assert from "node:assert/strict";
import { appendFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { GitHub } from "../../extensions/github/src/api/client.ts";
import type { Fetch } from "../../extensions/github/src/api/types.ts";

const API = "https://api.github.com/";

/** A call as the fakes record it: a GET's path below the API, any other its method, path and body. */
const callOf = (url: string, init: RequestInit): string => {
  const path = url.slice(API.length);
  const method = init.method ?? "GET";
  return method === "GET" ? path : `${method} ${path} ${String(init.body ?? "")}`.trimEnd();
};

// each call asks the token source anew: a token that lives an hour is renewed between calls
test("each API and git call asks the token source for its own repository and use", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-tokens-"));
  try {
    const log = join(dir, "env.log");
    const bin = join(dir, "fake");
    writeFileSync(
      bin,
      `#!/usr/bin/env node
require("fs").appendFileSync(${JSON.stringify(log)}, (process.env.GH_TOKEN ?? process.env.ABOX_GIT_PASSWORD) + " " + process.argv.slice(2).filter((a) => !a.startsWith("credential.helper")).join(" ") + "\\n");
process.stdout.write(process.argv.includes("user") ? "bot\\n" : "[]");
`,
      { mode: 0o755 },
    );
    const asked: string[] = [];
    let n = 0;
    const tokens = {
      async token(repo: string | null, use: "api" | "git"): Promise<string> {
        n += 1;
        asked.push(`${repo ?? "-"} ${use}`);
        return `tok${n}`;
      },
    };
    const { DEFAULT_COMMIT_AUTHOR } = await import("../../extensions/github/src/api/queries.ts");
    const { PatTokens } = await import("../../extensions/github/src/auth/token.ts");
    const { Git } = await import("../src/git.js");
    const { GitHubHost } = await import("../../extensions/github/src/host/host.ts");
    // the API answers in process, git is the script: both log the token they got, in one file, in order
    const fetch: Fetch = async (url, init) => {
      const token = /^Bearer (.*)$/.exec(new Headers(init.headers).get("authorization") ?? "")?.[1];
      appendFileSync(log, `${token} ${callOf(url, init)}\n`);
      return new Response(url.endsWith("/user") ? '{"login":"bot"}' : "[]", { status: 200 });
    };
    const gh = new GitHub({ tokens, fetch });
    await gh.listLabels("alice/site").catch(() => undefined);
    await gh.conversationComments("bob/api", 3);
    assert.equal(await gh.login(), "bot");
    // git asks GitHub's repo host, which asks the token source (a fetch: the `read` use) for each operation
    const host = new GitHubHost({ gh: gh as never, tokens });
    const git = new Git({ host, author: DEFAULT_COMMIT_AUTHOR, gitBin: bin, home: "/nonexistent/abox-test-home" }).forRepo("alice/site");
    // a local command holds no token and asks for none
    await git.tryRun(["status"]);
    await git.fetch(dir);
    await git.fetch(dir);
    assert.deepEqual(asked, ["alice/site api", "bob/api api", "- api", "alice/site read", "alice/site read"]);
    const lines = readFileSync(log, "utf8").trim().split("\n");
    assert.deepEqual(
      lines.map((l) => l.split(" ")[0]),
      ["tok1", "tok2", "tok3", "undefined", "tok4", "tok5"],
      "each child got the token asked for it, and only for it",
    );
    const pat = new PatTokens("ghp_same");
    assert.equal(await pat.token("a/b", "api"), "ghp_same");
    assert.equal(await pat.token(null, "git"), "ghp_same");
    assert.throws(() => new GitHub({ fetch }), /needs a token or a token source/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
