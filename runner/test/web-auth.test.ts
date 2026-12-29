import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { mintGrant } from "../dev/mint-grant.js";
import { OwnDir } from "../src/observe/own.js";
import { Auth, FAILURE_WINDOW_MS, GRANT_TTL_SECONDS, MAX_FAILURES, SESSION_SECONDS } from "../src/web/auth.js";

interface Box {
  root: string;
  grants: string;
  own: OwnDir;
  clock: { now: number };
  auth: Auth;
  fresh(): Auth;
}

function box(): Box {
  const root = mkdtempSync(join(tmpdir(), "abox-auth-"));
  const grants = join(root, "grants");
  mkdirSync(grants);
  const own = new OwnDir(join(root, "own"));
  const clock = { now: Date.parse("2026-11-03T10:00:00Z") };
  const make = (): Auth => new Auth({ grantsDir: grants, own, now: () => clock.now });
  return { root, grants, own, clock, auth: make(), fresh: make };
}

const cleanup = (b: Box): void => rmSync(b.root, { recursive: true, force: true });

test("the grant a minting script writes: the contract of abox web (cli/internal/cmds/webcmd/onbox.go)", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now, by: "charlie" });
    assert.match(grant.hash, /^[0-9a-f]{64}$/);
    assert.equal(grant.hash, createHash("sha256").update(grant.token).digest("hex"));
    assert.equal(grant.exp, Math.floor(b.clock.now / 1000) + GRANT_TTL_SECONDS);
    assert.equal(GRANT_TTL_SECONDS, 300);
    assert.deepEqual(JSON.parse(readFileSync(grant.file, "utf8")), { exp: grant.exp, at: "2026-11-03T10:00:00.000Z", by: "charlie" });
  } finally {
    cleanup(b);
  }
});

test("a valid grant opens a session once; the same grant again is refused", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    const first = b.auth.login(grant.token);
    assert.equal(first.ok, true);
    if (!first.ok) return;
    assert.equal(first.maxAgeSeconds, 8 * 3600);
    assert.ok(b.auth.validate(first.session) !== null);
    assert.deepEqual(b.auth.login(grant.token), { ok: false, status: 401 });
    // a restart keeps the grant consumed (consumed.json) and loses the session (memory)
    const restarted = b.fresh();
    assert.deepEqual(restarted.login(grant.token), { ok: false, status: 401 });
    assert.equal(restarted.validate(first.session), null);
  } finally {
    cleanup(b);
  }
});

test("a grant that expired, never existed or has the wrong shape is refused, and the refusals are identical", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    b.clock.now += (GRANT_TTL_SECONDS + 1) * 1000;
    const expired = b.auth.login(grant.token);
    const unknown = b.auth.login("A".repeat(43));
    const shape = b.auth.login("short");
    const notString = b.auth.login({ not: "a string" });
    for (const result of [expired, unknown, shape, notString]) assert.deepEqual(result, { ok: false, status: 401 });
    assert.equal(b.own.exists("consumed.json"), false, "a refused grant is not recorded");
  } finally {
    cleanup(b);
  }
});

test("the last second of a grant still works", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    b.clock.now += GRANT_TTL_SECONDS * 1000;
    assert.equal(b.auth.login(grant.token).ok, true);
  } finally {
    cleanup(b);
  }
});

test("a grant file that is not JSON, has no exp, or is huge is refused", () => {
  const b = box();
  try {
    const mint = (content: string): string => {
      const token = `T${Math.random().toString(36).slice(2)}${"x".repeat(30)}`;
      writeFileSync(join(b.grants, createHash("sha256").update(token).digest("hex")), content);
      return token;
    };
    for (const content of ["not json", "{}", '{"exp":"soon"}', "[]", `{"exp":${Math.floor(b.clock.now / 1000) + 100},"pad":"${"x".repeat(5000)}"}`]) {
      assert.deepEqual(b.auth.login(mint(content)), { ok: false, status: 401 }, content.slice(0, 30));
    }
  } finally {
    cleanup(b);
  }
});

test("consumed.json records the hash until exp + 1 h, written atomically, mode 0600", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    assert.equal(b.auth.login(grant.token).ok, true);
    const file = b.own.path("consumed.json");
    assert.deepEqual(JSON.parse(readFileSync(file, "utf8")), { [grant.hash]: grant.exp });
    assert.equal(statSync(file).mode & 0o777, 0o600);

    b.clock.now += (GRANT_TTL_SECONDS + 3600 + 60) * 1000;
    const next = mintGrant(b.grants, { now: b.clock.now });
    assert.equal(b.auth.login(next.token).ok, true);
    assert.deepEqual(Object.keys(JSON.parse(readFileSync(file, "utf8"))), [next.hash]);
  } finally {
    cleanup(b);
  }
});

test("when the used grant cannot be recorded nobody gets in (fail closed)", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    const blocked = join(b.root, "blocked");
    writeFileSync(blocked, "x");
    const auth = new Auth({ grantsDir: b.grants, own: new OwnDir(blocked), now: () => b.clock.now });
    assert.deepEqual(auth.login(grant.token), { ok: false, status: 500 });
  } finally {
    cleanup(b);
  }
});

test("five failures in a minute lock login for the rest of the minute, a valid grant included", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    for (let i = 0; i < MAX_FAILURES; i += 1) assert.deepEqual(b.auth.login(`${"B".repeat(30)}${i}`), { ok: false, status: 401 });
    const locked = b.auth.login(grant.token);
    assert.equal(locked.ok, false);
    assert.equal(locked.ok === false && locked.status, 429);
    assert.ok(locked.ok === false && locked.status === 429 && locked.retryAfterSeconds >= 1 && locked.retryAfterSeconds <= 60);
    b.clock.now += FAILURE_WINDOW_MS + 1;
    assert.equal(b.auth.login(grant.token).ok, true);
  } finally {
    cleanup(b);
  }
});

test("a session lasts eight hours, a logout ends it, and the store is bounded", () => {
  const b = box();
  try {
    const grant = mintGrant(b.grants, { now: b.clock.now });
    const login = b.auth.login(grant.token);
    assert.ok(login.ok);
    if (!login.ok) return;
    b.clock.now += (SESSION_SECONDS - 1) * 1000;
    assert.ok(b.auth.validate(login.session) !== null);
    b.clock.now += 2000;
    assert.equal(b.auth.validate(login.session), null, "expired");

    const second = mintGrant(b.grants, { now: b.clock.now });
    const open = b.auth.login(second.token);
    assert.ok(open.ok);
    if (!open.ok) return;
    b.auth.logout(open.session);
    assert.equal(b.auth.validate(open.session), null);
    assert.equal(b.auth.validate(undefined), null);
    assert.equal(b.auth.validate("nope"), null);

    const live: string[] = [];
    for (let i = 0; i < 70; i += 1) {
      const grantN = mintGrant(b.grants, { now: b.clock.now });
      const result = b.auth.login(grantN.token);
      if (result.ok) live.push(result.session);
    }
    assert.equal(live.length, 70);
    assert.equal(live.filter((session) => b.auth.validate(session) !== null).length, 64);
  } finally {
    cleanup(b);
  }
});

test("an unreadable or missing grants directory is a refusal, not an error", () => {
  const b = box();
  try {
    const auth = new Auth({ grantsDir: join(b.root, "nope"), own: b.own, now: () => b.clock.now });
    assert.deepEqual(auth.login("C".repeat(43)), { ok: false, status: 401 });
    chmodSync(b.grants, 0o000);
    assert.deepEqual(b.auth.login("D".repeat(43)), { ok: false, status: 401 });
  } finally {
    chmodSync(b.grants, 0o755);
    cleanup(b);
  }
});
