/**
 * The e2e recorder's list of a run's GitHub calls (`ABOX_E2E_GH_CALLS`), which two runs are compared by: the writes in
 * order, grouped as the goldens group them, and the reads as a sorted set.
 */
import assert from "node:assert/strict";
import { test } from "node:test";

import { ghCallsFile, isApiRead } from "./e2e-golden.js";

const COMMENT_R = "POST /repos/o/r/issues/1/comments";
const LABEL_R = 'POST /repos/o/r/issues/1/labels {"labels":["agent-working"]}';
const COMMENT_S = "POST /repos/o/s/issues/2/comments";
const READ_R = "GET /repos/o/r/issues/1";
const STREAM = "GET /repos/o/r/issues/comments?since=<ts>&per_page=100";
const file = (calls: string[], grouping: "repository" | "run" | null = null): string => ghCallsFile(`${calls.join("\n")}\n`, grouping);

test("the writes keep their order within a repository; two repositories interleaved are the same when grouped", () => {
  assert.equal(file([LABEL_R, STREAM, COMMENT_R, READ_R, STREAM]), `# writes\n${LABEL_R}\n${COMMENT_R}\n# reads 3\n${READ_R}\n${STREAM}\n`);
  assert.notEqual(file([LABEL_R, COMMENT_R], "repository"), file([COMMENT_R, LABEL_R], "repository"));
  assert.equal(file([COMMENT_R, COMMENT_S, LABEL_R], "repository"), file([COMMENT_S, COMMENT_R, LABEL_R], "repository"));
  assert.notEqual(file([COMMENT_R, COMMENT_S, LABEL_R]), file([COMMENT_S, COMMENT_R, LABEL_R]));
});

test("reads and writes: a GET and a GraphQL query read; any other method, and a mutation, write", () => {
  assert.equal(isApiRead("GET /repos/o/r/issues/1"), true);
  assert.equal(isApiRead("GET /repos/o/r/pulls/3 accept=application/vnd.github.diff"), true);
  assert.equal(isApiRead('POST /repos/o/r/issues/1/labels {"labels":["x"]}'), false);
  assert.equal(isApiRead("DELETE /repos/o/r/issues/1/labels/x"), false);
  const query = 'POST /graphql {"query":"query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { t1: issueOrPullRequest(number: 1) { ... on Issue { state } } } }","variables":{"owner":"o","name":"r"}}';
  assert.equal(isApiRead(query), true, "a GraphQL query reads, its variables in its body");
  assert.equal(isApiRead('POST /graphql {"query":"mutation { addReaction }"}'), false);
  assert.equal(isApiRead('POST /repos/o/r/labels {"name":"x","color":"fff","description":"d"}'), false);
});
