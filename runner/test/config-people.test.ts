/** `people` as agentd reads it: box.Validate's rules; GitHub's `ghost` is never listed. */
import { test } from "node:test";
import assert from "node:assert/strict";

import { peopleFrom } from "../src/config-people.js";

test("GitHub's ghost is left out of a list that holds it anyway, with a log line; the person keeps its other ids", (t) => {
  const lines: string[] = [];
  t.mock.method(process.stderr, "write", (line: string) => (lines.push(line), true));
  assert.deepEqual(peopleFrom([{ name: "alice", ids: ["github:alice", "github:Ghost"] }], "people"), [{ name: "alice", ids: ["github:alice"] }]);
  assert.deepEqual(peopleFrom([{ name: "nobody", ids: ["github:ghost"] }], "projects[0].people"), [{ name: "nobody", ids: [] }], "a person with no id left matches no one");
  assert.equal(lines.length, 2);
  const line = JSON.parse(lines[0]!) as Record<string, unknown>;
  assert.deepEqual([line.level, line.msg, line.at], ["warn", "github:ghost names a deleted account and cannot be listed: left out", "people[0].ids"]);
  t.mock.restoreAll();
  assert.deepEqual(peopleFrom([{ name: "bob", ids: ["github:ghostly", "slack:ghost"] }], "people"), [{ name: "bob", ids: ["github:ghostly", "slack:ghost"] }], "only GitHub's ghost");
});

test("an id may be fixed to an account; a login is listed once, whatever its account; ghost's is left out too", (t) => {
  const ids = (...list: string[]) => peopleFrom([{ name: "alice", ids: list }], "people")[0]!.ids;
  assert.deepEqual(ids("github:alice#583231", "slack:U1"), ["github:alice#583231", "slack:U1"]);
  for (const id of ["github:alice#", "github:#1", "github:alice#1#2", "github:alice#a b"]) assert.throws(() => ids(id), /people\[0\]\.ids\[0\] must be/, id);
  assert.throws(() => ids("github:alice", "github:Alice#1"), /people\[0\]\.ids\[1\] repeats people\[0\]\.ids\[0\]/);
  t.mock.method(process.stderr, "write", () => true);
  assert.deepEqual(ids("github:ghost#10137"), []);
});
