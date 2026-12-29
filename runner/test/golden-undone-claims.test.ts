/**
 * The e2e recorder's `withoutUndoneClaims`: a claim undone at once (the working label added, then removed
 * by the very next write) leaves a scenario's writes; any other label write stays.
 */
import assert from "node:assert/strict";
import { test } from "node:test";

import { withoutUndoneClaims } from "./e2e-golden.js";

const add = (n: number, label = "agent:working") => ({ body: { labels: [label] }, method: "POST", path: `/repos/o/r/issues/${n}/labels`, status: 200 });
const remove = (n: number, label = "agent:working") =>
  ({ method: "DELETE", path: `/repos/o/r/issues/${n}/labels/${encodeURIComponent(label)}`, status: 204 });
const eyes = { body: { content: "eyes" }, method: "POST", path: "/repos/o/r/issues/comments/1000/reactions", status: 201 };

test("a claim undone at once and taken again reads as the one claim", () => {
  assert.deepEqual(withoutUndoneClaims([add(1), remove(1), add(1), eyes]), [add(1), eyes]);
});

test("a removal that is not the claim's undo stays", () => {
  for (const writes of [
    [add(1), eyes, remove(1)], // not at once
    [add(1), remove(2)], // another issue
    [add(1, "agent:review"), remove(1, "agent:review")], // another label
    [remove(1), add(1)], // the label taken away, then a claim
  ]) {
    assert.deepEqual(withoutUndoneClaims(writes), writes);
  }
});
