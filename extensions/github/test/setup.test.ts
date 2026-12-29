// The github extension's guided setup (extension.json `setup`) and its three reads (src/ops/setup.ts: app_help,
// app_reach, token_help), each a SetupShow, on a fake GitHub API on this machine.
import type { OpRequest } from "abox:ext";
import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import { HINTS } from "../src/auth/hints.ts";
import { APP_KEY, ops, type OpContext } from "../src/ops/ops.ts";
import { FINE_TOKEN_PAGE, INSTALLED_WAIT, appHelp, appReach, tokenHelp, whoami } from "../src/ops/setup.ts";

const pem = generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" }).toString();
const appKey = `app_id=42\n${pem.trim()}\n`;
const PERMS = { metadata: "read", contents: "write", issues: "write", pull_requests: "write" };
const manifest = JSON.parse(readFileSync(new URL("../extension.json", import.meta.url), "utf8")) as {
  ops: Record<string, { args?: Record<string, { type: string; pattern?: string }>; write?: boolean; seals?: string[]; sets?: string[]; handoff?: unknown; callback?: boolean }>;
  setup: { then: string; person: string; choices: { label: string; steps: { show?: string; op?: string; handoff?: string; ask?: string[]; files?: Record<string, string>; args?: Record<string, unknown> }[] }[] };
  commands: unknown;
};

interface Install {
  account: string;
  repos: string[];
  perms?: Record<string, string>;
}

/** GitHub's API: the App abox-box (id 42, owned by `owner`), its installations as given, the token user alice; down:
 * every call a 503. */
async function fakeGitHub(t: TestContext, installs: Install[], down = false, owner = { login: "acme", type: "Organization" }): Promise<string> {
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const at = `${req.method} ${req.url}`;
      const send = (code: number, body: unknown): void => {
        res.writeHead(code, { "Content-Type": "application/json" });
        res.end(JSON.stringify(body));
      };
      if (down) return send(503, { message: "Service Unavailable" });
      if (at === "GET /app") return send(200, { id: 42, slug: "abox-box", name: "abox-box", owner, permissions: PERMS });
      if (at === "GET /user") return send(200, { login: "alice", name: "Alice" });
      if (at.startsWith("GET /app/installations")) {
        return send(200, installs.map((i, n) => ({ id: n + 1, account: { login: i.account, type: "Organization" }, permissions: i.perms ?? PERMS })));
      }
      const mint = /^POST \/app\/installations\/([0-9]+)\/access_tokens$/.exec(at);
      if (mint !== null) return send(201, { token: `ghs_${mint[1]}${"b".repeat(35)}`, expires_at: "2030-01-01T00:00:00Z" });
      if (at.startsWith("GET /installation/repositories")) {
        const n = Number(String(req.headers.authorization ?? "").replace(/^(Bearer|token) ghs_/, "").charAt(0));
        const repos = installs[n - 1]?.repos ?? [];
        return send(200, { repositories: repos.map((full_name) => ({ full_name, default_branch: "main", private: false })) });
      }
      send(404, { message: "Not Found" });
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

// the op's name only labels the call: the request abox:ext gives an op has none
const request = (_op: string): OpRequest => ({ args: {}, options: {}, box: {} });
const context = (api: string, sealed: Record<string, string> = {}): OpContext => ({ api, credential: (name) => sealed[name] ?? null, host: "my-box" });
const INSTALL_URL = "https://github.com/apps/abox-box/installations/new";

test("app_help: GitHub's pages for an App's ID and key, and permissions.json's levels read by the extension", async () => {
  const perms = JSON.parse(readFileSync(new URL("../src/auth/permissions.json", import.meta.url), "utf8")) as { required: Record<string, string> };
  assert.deepEqual(perms.required, PERMS, "the fixture's permissions are permissions.json's");
  const got = (await appHelp(request("app_help"), context("http://127.0.0.1:9"))).result;
  assert.deepEqual(got, {
    lines: [
      "A GitHub App you already have. From GitHub:",
      "  App ID        GitHub > Settings > Developer settings > GitHub Apps > the App > General (\"App ID\");",
      "                an organisation's App: its Settings > Developer settings > GitHub Apps",
      "  private key   the same page, \"Private keys\" > Generate a private key (a .pem file is downloaded)",
      "  installed     the App's \"Install App\" tab, on the repositories abox works on",
      "  permissions   Repository permissions: contents write, issues write, metadata read, pull_requests write (optional: workflows write)",
    ],
    link: { label: "Your GitHub Apps", url: "https://github.com/settings/apps" },
  });
});

test("app_reach: installed nowhere: the install link and the wait", async (t) => {
  const api = await fakeGitHub(t, []);
  const got = (await appReach(request("app_reach"), context(api, { [APP_KEY]: appKey }))).result;
  assert.deepEqual(got, {
    lines: ["The App is installed nowhere yet: install it on your repositories."],
    link: { label: "Install the App on the repositories the agents work on", url: INSTALL_URL },
    wait: "Press Enter once it is installed",
  });
  assert.equal(INSTALLED_WAIT, "Press Enter once it is installed");
});

test("app_reach: where it is installed and the repositories it reaches, with no wait", async (t) => {
  const api = await fakeGitHub(t, [{ account: "acme", repos: ["acme/web"] }]);
  assert.deepEqual((await appReach(request("app_reach"), context(api, { [APP_KEY]: appKey }))).result, {
    lines: ["The App abox-box is installed on acme.", "The App reaches 1 repository: acme/web."],
  });
  const many = await fakeGitHub(t, [{ account: "acme", repos: ["acme/a", "acme/b"] }, { account: "octo", repos: ["octo/c", "octo/d", "octo/e"] }]);
  assert.deepEqual((await appReach(request("app_reach"), context(many, { [APP_KEY]: appKey }))).result, {
    lines: ["The App abox-box is installed on acme, octo.", "The App reaches 5 repositories: acme/a, acme/b, octo/c and 2 more."],
  });
});

test("app_reach: an account that has not accepted the permissions, and an installation that reaches no repository", async (t) => {
  const api = await fakeGitHub(t, [{ account: "acme", repos: [], perms: { metadata: "read", contents: "read" } }]);
  assert.deepEqual((await appReach(request("app_reach"), context(api, { [APP_KEY]: appKey }))).result, {
    lines: [
      "The App abox-box is installed on acme.",
      "acme has not accepted the App's permissions: contents, issues, pull_requests (its installation's page on GitHub).",
      "The App reaches no repository: choose them on its installation's page on GitHub.",
    ],
    link: { label: "Install the App on the repositories the agents work on", url: INSTALL_URL },
    wait: INSTALLED_WAIT,
  });
});

test("app_reach: no key is a refusal naming the fix; GitHub's silence is a line, so the setup goes on", async (t) => {
  const none = await appReach(request("app_reach"), context("http://127.0.0.1:9"));
  assert.equal(none.result.error, `no App key is sealed. ${HINTS.noAppKey}`);
  assert.match(HINTS.noAppKey, /Run sudo abox github app /);
  const api = await fakeGitHub(t, [], true);
  const got = (await appReach(request("app_reach"), context(api, { [APP_KEY]: appKey }))).result as { lines: string[]; wait?: string };
  assert.equal(got.lines.length, 2);
  assert.match(got.lines[0] ?? "", /^Could not read what the App reaches: GitHub App: .+\.$/);
  assert.equal(got.lines[1], HINTS.view);
  assert.equal(got.wait, undefined);
  assert.doesNotMatch(JSON.stringify(got), /BEGIN|PRIVATE KEY/, "the key is never in the answer");
});

test("token_help: the classic page (the repo scope, the note abox-HOST) and the fine-grained page", async () => {
  assert.deepEqual((await tokenHelp(request("token_help"), context("http://127.0.0.1:9"))).result, {
    lines: [
      "Make a token on GitHub, then paste it here. Either kind works:",
      "  classic       https://github.com/settings/tokens/new?scopes=repo&description=abox-my-box",
      "  fine-grained  https://github.com/settings/personal-access-tokens/new",
      "A fine-grained token needs Contents, Issues and Pull requests (read and write) and Metadata (read), on the repositories.",
      "abox ignores the comments of the token's own account. When the setup asks for your login, give the account you comment",
      "from, not the token's.",
    ],
  });
  assert.equal(FINE_TOKEN_PAGE, "https://github.com/settings/personal-access-tokens/new");
  const odd = (await tokenHelp(request("token_help"), { ...context("http://127.0.0.1:9"), host: "a b&c" })).result as { lines: string[] };
  assert.match(odd.lines[1] ?? "", /description=abox-a%20b%26c$/);
});

test("the setup names only the extension's declared ops: each show a read in the ops table, each asked arg declared", () => {
  const { setup } = manifest;
  assert.deepEqual(setup.choices.map((c) => c.label), ["A new GitHub App (recommended)", "A GitHub App you have", "A token"]);
  assert.equal(setup.then, "repos.host");
  assert.equal(setup.person, "whoami");
  assert.ok(manifest.ops.whoami !== undefined && !manifest.ops.whoami.write && typeof ops.whoami === "function", "whoami is a read");
  for (const c of setup.choices) {
    for (const st of c.steps) {
      const name = st.show ?? st.op ?? st.handoff ?? "";
      const op = manifest.ops[name];
      assert.ok(op !== undefined, `${c.label}: ${name} is declared`);
      assert.equal(typeof ops[name], "function", `${c.label}: ${name} is in the ops table`);
      if (st.show !== undefined) assert.ok(!op.write && op.seals === undefined && op.sets === undefined && op.handoff === undefined, `${name} is a read`);
      if (st.handoff !== undefined) assert.ok(op.handoff !== undefined, `${name} is a hand-off`);
      for (const k of [...(st.ask ?? []), ...Object.keys(st.args ?? {}), ...Object.keys(st.files ?? {})]) {
        assert.ok(op.args?.[k] !== undefined, `${c.label}: ${name} declares ${k}`);
      }
    }
  }
  const steps = setup.choices.map((c) => c.steps);
  assert.deepEqual(steps[0], [{ handoff: "app_begin", ask: ["owner", "org", "workflows"] }]);
  assert.deepEqual(steps[1], [{ show: "app_help" }, { op: "set_app", ask: ["app_id", "key"], files: { key: "key" }, retry: true }, { show: "app_reach" }]);
  assert.deepEqual(steps[2], [{ show: "token_help" }, { op: "set_token", ask: ["token"], args: { use: true }, retry: true }]);
  for (const name of Object.keys(manifest.ops)) assert.equal(typeof ops[name], "function", `${name} is in the ops table`);
  // the token is one word on one line, refused by its pattern before anything runs (JS and Go read the class alike)
  const shape = new RegExp(manifest.ops.set_token?.args?.token?.pattern ?? "");
  assert.ok(shape.test("ghp_abc123") && !shape.test("ghp_a ghp_b") && !shape.test("ghp_a\tb") && !shape.test("a\nb") && !shape.test(""));
  // abox github: its verbs run its own ops
  assert.deepEqual(manifest.commands, {
    word: "github", summary: "show the box's GitHub connection and repository access", default: "repos.host",
    verbs: {
      setup: { summary: "connect the box to GitHub (asks for an App or a token)", setup: true },
      app: { summary: "test an App's key, seal it and switch to it", op: "set_app", files: { key: "key" } },
      token: { summary: "test a token, seal it and switch to it", op: "set_token", args: { use: true }, files: { token: "token-file" } },
    },
  });
});

test("whoami: the App's owner when it is a person; {} for a token, an organisation or a failure", async (t) => {
  const token: OpRequest = { args: {}, options: { auth: "token" }, box: {} };
  const person = await fakeGitHub(t, [], false, { login: "bob", type: "User" });
  assert.deepEqual((await whoami(token, context(person, { github_token: "ghp_test" }))).result, {}, "the box ignores the token's own account");
  assert.deepEqual((await whoami(request("whoami"), context(person, { [APP_KEY]: appKey }))).result, { source: "github", id: "bob" });
  const org = await fakeGitHub(t, []);
  assert.deepEqual((await whoami(request("whoami"), context(org, { [APP_KEY]: appKey }))).result, {});
  const down = await fakeGitHub(t, [], true);
  assert.deepEqual((await whoami(request("whoami"), context(down, { [APP_KEY]: appKey }))).result, {});
  assert.deepEqual((await whoami(request("whoami"), context(person))).result, {}, "no key sealed");
  assert.deepEqual((await whoami(request("whoami"), context(person, { [APP_KEY]: "not a key" }))).result, {}, "a key that does not parse");
});
