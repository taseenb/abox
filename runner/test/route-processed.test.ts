// The core's items (runner/src/route.ts): the processed set and the refusal throttle. What an item does:
// control.test.ts. The extension's own parse and recognition tests are extensions/github/test/mention.test.ts. The
// items are trigger@1's neutral ones (fake-ports.ts).
import { test } from "node:test";
import assert from "node:assert/strict";

import type { Deps } from "../src/daemon/deps.js";
import { pruneProcessedMentions } from "../src/daemon/mentions.js";
import { pruneProcessed, recordRefusal, refusalDue } from "../src/route.js";
import { item } from "./fake-ports.js";


// --- the processed set ---

test("pruning drops old entries first and caps the size", () => {
  const now = Date.parse("2026-11-01T12:00:00Z");
  const day = 86_400_000;
  const processed: Record<string, string> = {
    old: new Date(now - 100 * day).toISOString(),
    a: new Date(now - 3 * day).toISOString(),
    b: new Date(now - 2 * day).toISOString(),
    c: new Date(now - 1 * day).toISOString(),
  };
  assert.deepEqual(Object.keys(pruneProcessed(processed, now)).sort(), ["a", "b", "c"]);
  assert.deepEqual(Object.keys(pruneProcessed(processed, now, { maxEntries: 2 })).sort(), ["b", "c"]);
});

test("what a source may give again since its last acknowledgement is kept whatever the count", () => {
  const now = Date.parse("2026-11-01T12:00:00Z");
  const hourAgo = new Date(now - 3_600_000).toISOString();
  const left = (at: string): number => {
    const processed = Object.fromEntries(Array.from({ length: 600 }, (_, i) => [`m${i}`, new Date(now - i * 1000).toISOString()]));
    const data = { sources: { fake: { cursor: "1", at }, gone: { cursor: "1", at: "2026-01-01T00:00:00Z" } }, mentions: { processed } };
    pruneProcessedMentions({ now: () => now, bound: () => ({ host: "fake", sources: ["fake"] }), state: { data } } as unknown as Deps);
    return Object.keys(data.mentions.processed).length;
  };
  assert.deepEqual([left(hourAgo), left(new Date(now).toISOString())], [600, 500]);
});

/** The item's own thread (the issue or pull request its comment is on), as the throttle keys it. */
const threadOf = (number: number, id: number): string => item("acme/widgets", number, id, "do it").thread;

test("an untrusted mention gets one reply per thread per hour", () => {
  const stranger = threadOf(7, 11);
  const t = (iso: string) => Date.parse(iso);
  let throttle = {};
  assert.equal(refusalDue(throttle, stranger, t("2026-11-01T10:00:00Z")), true);
  throttle = recordRefusal(throttle, stranger, t("2026-11-01T10:00:00Z"));
  assert.equal(refusalDue(throttle, stranger, t("2026-11-01T10:59:59Z")), false);
  assert.equal(refusalDue(throttle, stranger, t("2026-11-01T11:00:01Z")), true);
  const otherThread = threadOf(8, 12);
  assert.equal(refusalDue(throttle, otherThread, t("2026-11-01T10:30:00Z")), true);
});

test("recording a refusal forgets threads whose window has passed", () => {
  const first = threadOf(1, 1);
  const second = threadOf(2, 2);
  let throttle = recordRefusal({}, first, Date.parse("2026-11-01T08:00:00Z"));
  throttle = recordRefusal(throttle, second, Date.parse("2026-11-01T10:00:00Z"));
  assert.deepEqual(Object.keys(throttle), ["acme/widgets#2"]);
});
