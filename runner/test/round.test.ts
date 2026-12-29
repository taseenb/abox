/**
 * A question round: its comment (model text masked and scoped) and the parser of a person's reply (each
 * reply form, a number not open, unnumbered text; only an exact form is code's).
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import type { DecisionEntry } from "../src/run/decisions-prompt.js";
import { notedText, parseReply, renderRound, roundFooter, unplacedText, withoutUnseen } from "../src/run/round.js";

const entry = (n: number, extra: Partial<DecisionEntry> = {}): DecisionEntry => ({
  n, round: 1, by: "triage", topic: `Topic ${n}`, question: `Question ${n}?`, recommended: `rec ${n}`, ...extra,
});
const OPEN = [entry(1), entry(2, { options: ["SQLite", "MySQL"] }), entry(3)];

test("N yes, y, ok and 👍 take the recommendation; trailing punctuation is no matter", () => {
  for (const word of ["yes", "Yes.", "y", "ok", "OK!", "👍"]) {
    assert.deepEqual(parseReply(`1 ${word}`, OPEN), { answers: [{ n: 1, text: "rec 1", how: "yes" }], unplaced: false, exact: true }, word);
  }
});

test("N b takes an option; on a question with no options a letter answers nothing", () => {
  assert.deepEqual(parseReply("2 b", OPEN).answers, [{ n: 2, text: "MySQL", how: "reply" }]);
  assert.deepEqual(parseReply("2) a", OPEN).answers, [{ n: 2, text: "SQLite", how: "reply" }]);
  assert.deepEqual(parseReply("2 d", OPEN), { answers: [], unplaced: true, exact: false }, "no option d");
  assert.deepEqual(parseReply("3 b", OPEN), { answers: [], unplaced: true, exact: false }, "question 3 has no options");
});

test("N: text, N. text, N) text and N text are free answers", () => {
  for (const reply of ["3: use Postgres", "3. use Postgres", "3) use Postgres", "3 use Postgres", "#3 use Postgres"]) {
    assert.deepEqual(parseReply(reply, OPEN).answers, [{ n: 3, text: "use Postgres", how: "reply" }], reply);
  }
});

test("a mix on one line, and one answer a line", () => {
  const want = [
    { n: 1, text: "rec 1", how: "yes" },
    { n: 2, text: "MySQL", how: "reply" },
    { n: 3, text: "use Postgres", how: "reply" },
  ];
  assert.deepEqual(parseReply("1 yes, 2 b, 3: use Postgres", OPEN), { answers: want, unplaced: false, exact: true });
  assert.deepEqual(parseReply("- 1 yes\n- 2 b\n3: use Postgres", OPEN).answers, want);
  assert.deepEqual(parseReply("1 yes; 3: use Postgres", OPEN).answers, [want[0], want[2]]);
});

test("a comma before a number that is not open stays in the answer; a later line continues a free answer", () => {
  assert.deepEqual(parseReply("3: open ports 80, 443", OPEN).answers, [{ n: 3, text: "open ports 80, 443", how: "reply" }]);
  assert.deepEqual(parseReply("1 yes\n3: use Postgres\nbecause we run it already", OPEN).answers, [
    { n: 1, text: "rec 1", how: "yes" },
    { n: 3, text: "use Postgres\nbecause we run it already", how: "reply" },
  ]);
});

test("a full stop before an open question's number splits a line", () => {
  assert.deepEqual(parseReply("1 yes. 2: length only. 3: a, a single file", OPEN).answers, [
    { n: 1, text: "rec 1", how: "yes" },
    { n: 2, text: "length only", how: "reply" },
    { n: 3, text: "a, a single file", how: "reply" },
  ]);
  assert.deepEqual(parseReply("1: yes. 2 b", OPEN).answers, [
    { n: 1, text: "rec 1", how: "yes" },
    { n: 2, text: "MySQL", how: "reply" },
  ]);
  assert.deepEqual(parseReply("1: use v1.5. 2: a", OPEN).answers, [
    { n: 1, text: "use v1.5", how: "reply" },
    { n: 2, text: "SQLite", how: "reply" },
  ]);
});

test("a full stop stays text: no white space after it, or a number that is not open", () => {
  assert.deepEqual(parseReply("3: use 1.5 or v2.0", OPEN).answers, [{ n: 3, text: "use 1.5 or v2.0", how: "reply" }]);
  assert.deepEqual(parseReply("3: see 2.4 more", OPEN).answers, [{ n: 3, text: "see 2.4 more", how: "reply" }]);
  assert.deepEqual(parseReply("3: see 2. 4 more", OPEN).answers, [{ n: 3, text: "see 2. 4 more", how: "reply" }], "4 is unknown");
  const closed = [entry(1), entry(3)];
  assert.deepEqual(parseReply("1: keep it. 2 is done already", closed).answers, [
    { n: 1, text: "keep it. 2 is done already", how: "reply" },
  ], "2 is closed");
});

test("a line that starts with free text is kept whole: one question open, it is the answer", () => {
  assert.deepEqual(parseReply("Use port 80. 2 replicas", [entry(2)]), {
    answers: [{ n: 2, text: "Use port 80. 2 replicas", how: "reply" }], unplaced: false, exact: false,
  }, "not exact: the interpreter reads it first");
  assert.deepEqual(parseReply("Use port 80, 2 replicas; 1 region", [entry(1), entry(2)]), { answers: [], unplaced: true, exact: false }, "two open: nothing placed");
  assert.deepEqual(parseReply("1: a load balancer\nUse port 80. 2 replicas", [entry(1), entry(2)]).answers, [
    { n: 1, text: "a load balancer\nUse port 80. 2 replicas", how: "reply" },
  ], "a free line after a free answer continues it");
  const lettered = [entry(1), entry(2, { options: ["A", "B", "C", "D"] }), entry(3, { options: ["X", "Y"] })];
  assert.deepEqual(parseReply("1 yes. 2: d. 3: a", lettered).answers, [
    { n: 1, text: "rec 1", how: "yes" },
    { n: 2, text: "D", how: "reply" },
    { n: 3, text: "X", how: "reply" },
  ], "a line that starts with a number still splits");
});

test("a number not open is ignored; a reply of only such numbers answers nothing", () => {
  assert.deepEqual(parseReply("4 yes, 1 yes", OPEN).answers, [{ n: 1, text: "rec 1", how: "yes" }]);
  assert.deepEqual(parseReply("7: something", OPEN), { answers: [], unplaced: true, exact: false });
  assert.deepEqual(parseReply("7 Postgres", [entry(3)]), { answers: [], unplaced: true, exact: false }, "one open: a number not open is not its answer");
});

test("a bare yes, yes to all and all yes take every open recommendation", () => {
  for (const reply of ["yes", "Yes to all", "all yes!", "👍"]) {
    assert.deepEqual(parseReply(reply, OPEN).answers.map((a) => [a.n, a.how]), [[1, "yes"], [2, "yes"], [3, "yes"]], reply);
  }
});

test("unnumbered text: one question open, it is its answer; several, it answers nothing", () => {
  assert.deepEqual(parseReply("Use Postgres.\nWe run it already.", [entry(3)]), {
    answers: [{ n: 3, text: "Use Postgres.\nWe run it already.", how: "reply" }], unplaced: false, exact: false,
  });
  assert.deepEqual(parseReply("ok", [entry(3)]).answers, [{ n: 3, text: "rec 3", how: "yes" }]);
  assert.deepEqual(parseReply("Use Postgres.", OPEN), { answers: [], unplaced: true, exact: false });
  assert.deepEqual(parseReply("", OPEN), { answers: [], unplaced: true, exact: false });
});

test("a quoted line is skipped: quoting the round is not answering it", () => {
  const reply = "> 1. **Topic 1**: Question 1? → *Recommended: rec 1*\n\n2 a";
  assert.deepEqual(parseReply(reply, OPEN).answers, [{ n: 2, text: "SQLite", how: "reply" }]);
  assert.deepEqual(parseReply("> Which database?\nPostgres", [entry(3)]).answers, [{ n: 3, text: "Postgres", how: "reply" }], "one open: the quote is not in the answer");
  assert.deepEqual(parseReply("1 Postgres\n> 2 cache?", OPEN).answers, [{ n: 1, text: "Postgres", how: "reply" }], "a quoted line does not continue a free answer");
});

test("the round's comment: each question with its recommendation and options, then the go line with the prefix; the round in the footer", () => {
  const text = renderRound([entry(4, { options: ["SQLite", "MySQL"] }), entry(5)], { prefix: "/bot" });
  assert.equal(text, [
    "4. **Topic 4**: Question 4? → *Recommended: rec 4*",
    "   - a) SQLite",
    "   - b) MySQL",
    "5. **Topic 5**: Question 5? → *Recommended: rec 5*",
    "",
    "Reply here to answer, or `/bot go` to accept the recommendations for the rest.",
  ].join("\n"));
  assert.deepEqual(roundFooter(2, 5), { kind: "questions", detail: "round 2 of 5" });
});

test("the round's comment masks a secret in a question: none of the model's text posts it", () => {
  const secret = "ghp_" + "a".repeat(36);
  const text = renderRound([entry(1, { question: `Is ${secret} the token?`, recommended: `use ${secret}` })], undefined);
  assert.ok(!text.includes(secret), text);
  assert.match(text, /`\/abox go`/u);
});

test("a recommendation left out of the comment is none: a yes leaves its question open, and the option left out is gone", () => {
  const secret = "ghp_" + "a".repeat(36);
  const open = [entry(1, { recommended: `use ${secret}`, options: ["SQLite", secret, "MySQL"] }), entry(2, { question: `Is ${secret} right?` }), entry(3)].map((one) => withoutUnseen(one, undefined));
  assert.deepEqual(open.map((one) => one.recommended), ["", "", "rec 3"]);
  assert.deepEqual(open[0]!.options, ["SQLite", "MySQL"], "the letters are the comment's");
  assert.deepEqual(parseReply("yes", open).answers.map((one) => one.n), [3]);
  assert.deepEqual(parseReply("1 yes, 2 yes", open).answers, []);
  assert.match(renderRound(open, undefined), /1\. \*\*Topic 1\*\*: Question 1\? → \*No recommendation\*/);
});

test("exact: a numbered answer, its continuation, a bare yes, one open's option letter; never free text or a question", () => {
  const one = [entry(2, { options: ["SQLite", "MySQL"] })];
  for (const [text, open] of [["1 yes, 3: use Postgres", OPEN], ["2: Postgres\nwe run it", OPEN], ["yes", one], ["b", one], ["ok", one], ["4 yes, 1 yes", OPEN]] as const) {
    assert.equal(parseReply(text, open).exact, true, text);
  }
  for (const [text, open] of [["what is the difference between a and b?", one], ["Use MySQL", one], ["Thanks! 1 yes", OPEN], ["1 yes\nwhat does 2 mean?", OPEN], ["2", OPEN], ["2 z", OPEN]] as const) {
    assert.equal(parseReply(text, open).exact, false, text);
  }
});

test("a free `N text` or `N. text` is not exact (a sentence that starts with a number, a numbered list); `N:`, `N)`, `N yes`, `N b` are", () => {
  const open = [entry(1), entry(2, { options: ["SQLite", "MySQL"] })];
  for (const text of ["2 days ago this broke", "1 question: why not redis?", "1. refactor the parser\n2. add tests", "2. 8080", "1: use port 80, 2 replicas", "#2 8080", "5 people saw it\n2: 8080"]) {
    assert.equal(parseReply(text, open).exact, false, text);
  }
  for (const text of ["2: 8080", "2) 8080", "1 yes", "1. yes", "2 b", "2. a", "1 yes, 2: 8080", "4 yes, 1 yes"]) {
    assert.equal(parseReply(text, open).exact, true, text);
  }
  assert.deepEqual(parseReply("2 days ago this broke", open).answers, [{ n: 2, text: "days ago this broke", how: "reply" }], "still read, never placed by code");
});

test("the round's replies: what was noted and what is still open, the prefix's go", () => {
  assert.equal(
    unplacedText("/abox", [2, 4]),
    "abox could not match this to a question. Reply with its number, such as `2: …`, or `/abox go` for the recommendations. Still open: 2 and 4.",
  );
  assert.equal(notedText("@bot", [1, 3], [2, 4]), "Noted the answers to 1 and 3. Still open: 2 and 4. `@bot go` takes the recommendations for those.");
  assert.equal(notedText("/abox", [1], [2]), "Noted the answer to 1. Still open: 2. `/abox go` takes the recommendation for it.");
  assert.equal(unplacedText("/abox", [1, 2, 4]).endsWith("Still open: 1, 2 and 4."), true);
});
