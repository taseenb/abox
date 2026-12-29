import { test } from "node:test";
import assert from "node:assert/strict";

import type { Credential } from "../src/contracts.js";
import { credentials, deliverySecrets, secrets } from "../src/daemon/context.js";
import { publicScope } from "../src/daemon/links.js";
import { expiryOf, HELD_AFTER_EXPIRY_MS, HeldSecrets, holding } from "../src/daemon/held.js";
import type { Deps } from "../src/daemon/deps.js";
import { publicText } from "../src/publictext.js";
import { redact } from "../src/util.js";
import { invented } from "./invented.js";

// agentd's own credentials are refused in published text and delivered changes, not only masked in the log.
test("agentd's own credentials are checked before anything is posted or delivered", async () => {
  const password = invented("", 32);
  const d = {
    modelKeys: ["sk-provider-key-0123456789"],
    daemonSecrets: [password],
    held: { current: () => ["ghs_minted_token_0123456789"] },
    values: { env: () => ({}), plain: () => ["staging-sandbox"] },
    config: { repos: [{ slug: "o/r" }] },
    git: { hostRemote: async (slug: string) => `https://github.com/${slug}.git` },
    log: () => {},
  } as unknown as Deps;
  assert.deepEqual(credentials(d), ["sk-provider-key-0123456789", password, "ghs_minted_token_0123456789"]);
  assert.ok(secrets(d).includes(password) && secrets(d).includes("staging-sandbox"));
  assert.ok(deliverySecrets(d).modelKeys.includes(password));
  const scope = await publicScope(d, "o/r");
  assert.equal(scope.repoUrl, "https://github.com/o/r", "the repository's link is the repo host's remote without .git");
  assert.equal(publicText(`the server password is ${password}`, scope), null);
});

// Every password a repo host's `credential` answers is held: redacted in the log and refused in what is posted until it
// expires and an hour more; one that does not expire (a personal access token) for as long as agentd runs.
test("a credential the host hands git is redacted until it expires and an hour more; a token that does not expire, for good", async () => {
  let now = Date.parse("2026-11-22T12:00:00Z");
  const sink: string[] = ["model-key-0123456789"];
  const held = new HeldSecrets(sink, () => now);
  const answers = [
    { username: "x-access-token", password: "ghs_app_token_0000000001", expires_at: new Date(now + 3_600_000).toISOString() },
    { username: "x-access-token", password: "ghp_personal_token_0000001", expires_at: null },
  ];
  const host = { remote: async () => ({ url: "https://github.com/o/r.git" }), credential: async () => answers.shift() as Credential };
  const git = holding(host, held);

  const app = await git.credential({ slug: "o/r", use: "fetch" });
  const pat = await git.credential({ slug: "o/r", use: "push" });
  const line = (): string => redact(`git said ${app.password} and ${pat.password}`, sink);
  assert.equal(line(), "git said [REDACTED] and [REDACTED]", "held before git sees it");
  assert.deepEqual(held.current(), [app.password, pat.password]);

  now += 3_600_000 + HELD_AFTER_EXPIRY_MS;
  assert.equal(line(), "git said [REDACTED] and [REDACTED]", "an hour past its expiry it is still held");
  now += 1;
  assert.deepEqual(held.current(), [pat.password], "then it goes; the one that does not expire stays");
  assert.equal(line(), `git said ${app.password} and [REDACTED]`);
  assert.deepEqual(sink, ["model-key-0123456789", pat.password], "the log's list keeps what it had");

  const d = { modelKeys: [], daemonSecrets: [], held, config: { repos: [] } } as unknown as Deps;
  assert.deepEqual(credentials(d), [pat.password], "what is held is refused in what agentd posts");
  assert.equal(expiryOf({ expires_at: "not a time" }), null, "an expiry that does not parse holds it for good");
});
