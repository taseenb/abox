// The bounded once-sets: agentd's `d.discovery.left` and `d.requests.noted` say a key once, and
// keep at most 1,000 (their type in deps.ts); the oldest dropped is said once more.
import assert from "node:assert/strict";
import { test } from "node:test";

import { OnceSet } from "../src/shared.js";

test("OnceSet: a key is first once; past 1,000 keys the oldest is first again, the newest still held", () => {
  const once = new OnceSet();
  for (let i = 0; i < 1_000; i += 1) assert.equal(once.first(`k${i}`), true);
  assert.equal(once.first("k0"), false);
  assert.equal(once.first("k999"), false);
  assert.equal(once.first("k1000"), true); // the 1,001st drops k0
  assert.equal(once.first("k0"), true); // said once more (and k1 dropped for it)
  assert.equal(once.first("k1000"), false);
  assert.equal(once.first("k2"), false);
  assert.equal(once.first("k1"), true);
});

test("OnceSet: a smaller bound keeps the newest", () => {
  const once = new OnceSet(2);
  assert.deepEqual(["a", "b", "a", "c", "b", "a"].map((key) => once.first(key)), [true, true, false, true, false, true]);
});

