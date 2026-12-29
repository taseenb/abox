// The github extension's copies of agentd's helpers (extensions/github/lib/): the extension imports nothing
// from runner/src, so a copy could drift. The mention prefix and the unsafe characters answer as agentd's do on the same
// table, hostile inputs included. Running a child is one copy for both (contracts/lib/run.ts): the
// extension's environment drops the credentials and keeps every other name, agentd's also drops its providers' names.
import assert from "node:assert/strict";
import { test } from "node:test";

import { cleanEnv } from "../../contracts/lib/run.js";
import {
  DEFAULT_PREFIX as EXT_DEFAULT_PREFIX,
  PREFIX_PATTERN as EXT_PREFIX_PATTERN,
  errorMessage as extErrorMessage,
  isValidPrefix as extIsValidPrefix,
  stripUnsafeChars as extStripUnsafeChars,
  truncate as extTruncate,
} from "../../extensions/github/lib/text.ts";
import { DEFAULT_PREFIX, PREFIX_PATTERN, isValidPrefix } from "../src/config.js";
import { HostError } from "../src/contracts.js";
import { stripUnsafeChars } from "../src/safetext.js";
import { errorMessage, setScrubbedEnv, truncate, verifyEnv } from "../src/util.js";

test("the mention prefix: the same default, pattern and answers", () => {
  assert.equal(EXT_DEFAULT_PREFIX, DEFAULT_PREFIX);
  assert.equal(EXT_PREFIX_PATTERN.source, PREFIX_PATTERN.source);
  assert.equal(EXT_PREFIX_PATTERN.flags, PREFIX_PATTERN.flags);
  const prefixes = [
    "/abox", "/a", "/abox-dev", "/abox_2", "/ABOX", "abox", "/", "//abox", "/1abox", "/abox ", " /abox", "/abox\n",
    "/abox\u200b", "/аbox", "/abox/x", "/a.b", "", "/abox\u0000", `/${"a".repeat(500)}`,
  ];
  for (const prefix of prefixes) {
    assert.equal(extIsValidPrefix(prefix), isValidPrefix(prefix), JSON.stringify(prefix));
  }
});

test("cleanEnv: the extension's keeps a provider's name, agentd's verifyEnv drops it; both drop the credentials", (t) => {
  setScrubbedEnv(["SOME_PROVIDER_API_KEY"]);
  t.after(() => setScrubbedEnv([]));
  const base = {
    PATH: "/usr/bin", SOME_PROVIDER_API_KEY: "fake-model-key", GH_TOKEN: "fake-gh", GITHUB_TOKEN: "fake-github",
    CREDENTIALS_DIRECTORY: "/run/credentials/abox-github.service", OPENCODE_SERVER_PASSWORD: "fake-password", DO_NOT_TRACK: "0",
    ABOX_HARNESS_ENV_PREFIXES: "OPENCODE_",
  };
  const ext = cleanEnv(base, [], ["OPENCODE_"]);
  const agentd = verifyEnv(base);
  assert.equal(ext.SOME_PROVIDER_API_KEY, "fake-model-key");
  assert.equal(agentd.SOME_PROVIDER_API_KEY, undefined);
  for (const env of [ext, agentd]) {
    for (const name of ["GH_TOKEN", "GITHUB_TOKEN", "CREDENTIALS_DIRECTORY", "OPENCODE_SERVER_PASSWORD"]) assert.equal(env[name], undefined, name);
    assert.equal(env.DO_NOT_TRACK, "1");
    assert.equal(env.PATH, "/usr/bin");
  }
  const { SOME_PROVIDER_API_KEY: _, ...rest } = ext;
  assert.deepEqual(agentd, rest);
  assert.deepEqual(base.GH_TOKEN, "fake-gh"); // the caller's environment untouched
});

test("stripUnsafeChars: the same text out, every hiding character included", () => {
  const hiding = [
    0x00, 0x07, 0x1b, 0x7f, 0x85, 0x9b, 0xad, 0x34f, 0x61c, 0x115f, 0x1160, 0x17b4, 0x17b5, 0x180e, 0x200b, 0x200c, 0x200d,
    0x200e, 0x200f, 0x202a, 0x202e, 0x2060, 0x2066, 0x2069, 0x2800, 0x3164, 0xfe00, 0xfe0f, 0xfeff, 0xffa0, 0xe000, 0xf8ff,
    0xe0001, 0xe0100, 0xe01ef, 0xf0000, 0x2028, 0x2029,
  ].map((c) => String.fromCodePoint(c));
  const texts = [
    "plain text", "tabs\tand\nnewlines", "crlf\r\nand\rcr", "", "emoji 👍 and é", `all: ${hiding.join("")}`,
    ...hiding.map((c) => `a${c}b`),
  ];
  for (const text of texts) {
    assert.equal(extStripUnsafeChars(text), stripUnsafeChars(text), JSON.stringify(text));
  }
});

test("errorMessage and truncate: the same words", () => {
  const cause = new Error("gh api repos/acme/web failed: HTTP 404");
  for (const error of [
    new Error("plain"), new TypeError("typed"), new HostError("refused", "outer", { cause }), new HostError("auth", "alone"),
    "a string", { _tag: "Tagged" }, { message: "an object" }, null, undefined, 42, Object.assign(new Error(""), { name: "Named" }),
  ]) {
    assert.equal(extErrorMessage(error), errorMessage(error));
  }
  for (const [text, max] of [["short", 10], ["exactly ten", 11], ["a longer text than the limit", 8], ["", 0]] as const) {
    assert.equal(extTruncate(text, max), truncate(text, max));
  }
});
