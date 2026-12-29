/**
 * A not-actionable verdict's questions are round items, checked by the contract's one check
 * (`checkQuestions`): parsed with their options, a plain string or more than 5 refused, an actionable verdict's never read.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { postableQuestions, validateVerdict } from "../src/run/verdict.js";

const ITEM = { topic: "Branch", question: "Which branch should the fix target?", recommended: "main", options: ["release/1.0"] };
const vague = (questions: unknown) => validateVerdict({ actionable: false, summary: "Vague", reason: "", questions });

test("a not-actionable verdict's questions are round items, their options kept and unknown fields dropped", () => {
  const verdict = vague([ITEM, { topic: "Tests", question: "Add a test?", recommended: "Yes", extra: "dropped" }]);
  assert.deepEqual(verdict.questions, [ITEM, { topic: "Tests", question: "Add a test?", recommended: "Yes" }]);
  assert.equal(verdict.reason, "", "questions alone make a valid not-actionable verdict");
});

test("a plain string question is refused (no compatibility), and so is an item missing its recommendation", () => {
  assert.throws(() => vague(["Which branch?"]), /verdict\.questions\[0\] must be an object/);
  assert.throws(() => vague([{ topic: "Branch", question: "Which?" }]), /verdict\.questions\[0\]\.recommended is missing/);
  assert.throws(() => vague("Which branch?"), /verdict\.questions must be a list/);
});

test("more than 5 questions are refused; none at all needs a reason or an answer", () => {
  assert.throws(() => vague(Array.from({ length: 6 }, () => ITEM)), /6 questions\. The limit is 5/);
  assert.equal(vague(Array.from({ length: 5 }, () => ITEM)).questions.length, 5);
  assert.throws(() => vague([]), /reason is required/);
  assert.deepEqual(validateVerdict({ actionable: false, summary: "x", reason: "Needs credentials", questions: [] }).questions, []);
});

test("an actionable verdict's questions are never read", () => {
  assert.deepEqual(validateVerdict({ actionable: true, summary: "x", questions: ["stray"] }).questions, []);
});

test("the task's type is one word of the list, and anything else a model writes is left out", () => {
  const typeOf = (type: unknown) => validateVerdict({ actionable: true, summary: "x", type });
  for (const type of ["bug", "feature", "refactor", "docs", "chore"]) assert.equal(typeOf(type).type, type);
  for (const type of ["Bug", "question", "bug <script>", "", 7, null, undefined, ["bug"]]) assert.equal("type" in typeOf(type), false, String(type));
});

test("a blocked comment lists the questions as `topic: question`, public-safe", () => {
  assert.deepEqual(postableQuestions([ITEM], undefined), { shown: ["Branch: Which branch should the fix target?"], withheld: false });
});
