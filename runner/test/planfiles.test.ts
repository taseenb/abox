// The plan folder's name, and its files as the core reads them: each bound, a bad name, a gap in
// the numbers, no README, the estimate's range (the first `Budget:` line only), ticked `X`, and a title with a secret
// masked on the caller's path (`redact`, `postable`) before any post.
import { test } from "node:test";
import assert from "node:assert/strict";

import { branchFor, titleSlug } from "../src/run/branch.js";
import { postable, WITHHELD } from "../src/run/comments.js";
import { redact } from "../src/util.js";
import { MAX_PLAN_BOXES, MAX_PLAN_FILE_BYTES, MAX_PLAN_PHASES, parsePlan, planDir, type PlanResult } from "../src/run/planfiles.js";

const README = "# Plan\n\nThe goal.\n\nBudget: $12\n";
const phase = (title: string, boxes = "- [ ] one\n- [x] two\n"): string => `${title ? `# ${title}\n\n` : ""}${boxes}`;
const plan = (files: Record<string, string>): PlanResult => parsePlan(new Map(Object.entries(files)));
const why = (result: PlanResult): string => (result.ok ? "" : result.why);

test("the folder: the plan folder, the issue's number and the title's slug as the branch's, 40 characters at most", () => {
  assert.equal(planDir("plans", 7, "Add a settings loader!"), "plans/7-add-a-settings-loader");
  assert.equal(planDir("docs/plans/", 7, "Ünïcode — title"), `docs/plans/7-${branchFor("x", "Ünïcode — title").slice("agent/x-".length)}`);
  assert.equal(planDir("plans", 3, "***"), "plans/3");
  const long = "a very long title that goes on and on past the slug's forty characters";
  const slug = planDir("plans", 1, long).slice("plans/1-".length);
  assert.ok(slug.length <= 40 && !slug.endsWith("-"));
  assert.ok(branchFor("issue-1", long).startsWith(`agent/issue-1-${slug}`), "the branch's slug, cut at 40");
});

test("a slug ends on a whole word: a cut inside a word goes back to the last whole one", () => {
  // a title cut at 40 it ended "two-phase", a word the planner wrote whole
  assert.equal(planDir("plans", 169, "1.31.5 smoke: a word counter in two phases"), "plans/169-1-31-5-smoke-a-word-counter-in-two");
  assert.equal(titleSlug("add a settings loader please", 21), "add-a-settings-loader", "a cut on a `-` keeps the word");
  assert.equal(titleSlug("add a settings loader", 21), "add-a-settings-loader", "an exact fit");
  assert.equal(titleSlug("add a settings loader", 20), "add-a-settings", "a cut inside a word");
  assert.equal(titleSlug("add a settings- loader", 15), "add-a-settings", "a cut after the last `-`");
  const word = "a".repeat(60);
  assert.equal(titleSlug(word, 40), "a".repeat(40), "a first word longer than the limit is cut");
  assert.equal(titleSlug(`${word} b`, 40), "a".repeat(40));
  assert.equal(titleSlug(`fix ${word}`, 40), "fix", "a long second word is left out");
  // the branch's at 48, by the same rule
  const branch = branchFor("issue-1", "Create feature.txt containing the word implemented.");
  assert.equal(branch, "agent/issue-1-create-feature-txt-containing-the-word");
  assert.ok(branchFor("issue-1", "word ".repeat(20)).length <= "agent/issue-1-".length + 48);
  assert.equal(branchFor("issue-1", "x".repeat(200)), `agent/issue-1-${"x".repeat(48)}`);
});

test("a valid plan: phases in order, titles, counts with `x` and `X` ticked, `*` boxes and indented ones, the estimate", () => {
  const result = plan({
    "README.md": README,
    "phase-2-tests.md": phase("Tests", "* [X] a\n  - [ ] b\n- [] not a box\n-  [ ] not one either\n- [ ]\n"),
    "phase-1-loader.md": phase("The loader", "- [x] a\n- [X] b\n- [ ] c\n"),
    "notes.md": "not the plan's",
  });
  assert.deepEqual(result, {
    ok: true,
    plan: {
      estimate: 12,
      phases: [
        { file: "phase-1-loader.md", n: 1, title: "The loader", done: 2, total: 3 },
        { file: "phase-2-tests.md", n: 2, title: "Tests", done: 1, total: 2 },
      ],
    },
  });
});

test("a title: the first `# ` line, else the name; cut at 80 characters", () => {
  const result = plan({
    "README.md": README,
    "phase-1-no-title.md": "## not a title\n- [ ] a\n",
    "phase-2-long.md": `# ${"é".repeat(100)}\n# second\n- [ ] a\n`,
  });
  assert.ok(result.ok);
  assert.equal(result.plan.phases[0]?.title, "no-title");
  assert.equal(result.plan.phases[1]?.title, "é".repeat(80));
});

test("the estimate: a whole number 1 to 500 on the first `Budget:` line; else none", () => {
  const estimate = (readme: string): number | undefined => {
    const result = plan({ "README.md": readme, "phase-1-a.md": phase("A") });
    assert.ok(result.ok);
    return result.plan.estimate;
  };
  assert.equal(estimate("Budget: $1\n"), 1);
  assert.equal(estimate("x\n  Budget:  $500  \r\n"), 500);
  for (const bad of ["Budget: $0", "Budget: $501", "Budget: $2.5", "Budget: 5", "Budget: $-3", "no budget"]) assert.equal(estimate(`${bad}\n`), undefined, bad);
  assert.equal(estimate("Budget: $900\nBudget: $5\n"), undefined, "a second Budget: line is ignored");
  assert.equal(estimate("Budget: $7\nBudget: $5\n"), 7);
});

test("invalid: no README, no phase, a bad name, a phase past 12, a gap, a duplicate, past each bound", () => {
  assert.equal(why(plan({ "phase-1-a.md": phase("A") })), "The plan has no README.md.");
  assert.match(why(plan({ "README.md": README })), /no phase file/);
  for (const name of ["phase-1-Bad.md", "phase-01-a.md", "phase-1-a_b.md", "phase-x-a.md", "phase-1-.md", "phase-1-a.txt", `phase-1-${"a".repeat(41)}.md`]) {
    assert.match(why(plan({ "README.md": README, [name]: phase("A") })), /is not phase-N-NAME\.md/, name);
  }
  assert.match(why(plan({ "README.md": README, "phase-1-a.md": phase("A"), "phase-13-a.md": phase("A") })), /is not phase-N-NAME\.md/);
  assert.match(why(plan({ "README.md": README, "phase-1-$(rm -rf).md": phase("A") })), /^The name of a file is not/);
  assert.equal(why(plan({ "README.md": README, "phase-1-a.md": phase("A"), "phase-3-c.md": phase("C") })), "The plan has no file for phase 2: the phases are numbered from 1 with no gap.");
  assert.match(why(plan({ "README.md": README, "phase-2-b.md": phase("B") })), /no file for phase 1/);
  assert.equal(why(plan({ "README.md": README, "phase-1-a.md": phase("A"), "phase-1-b.md": phase("B") })), "The plan has two files for phase 1.");
  const twelve = Object.fromEntries(Array.from({ length: MAX_PLAN_PHASES }, (_, i) => [`phase-${i + 1}-p.md`, phase("P")]));
  assert.ok(plan({ "README.md": README, ...twelve }).ok);
  assert.match(why(plan({ "README.md": README, "phase-1-a.md": "# A\nno boxes\n" })), /phase-1-a\.md has no checkbox/);
  const boxes = (n: number): string => "- [ ] x\n".repeat(n);
  assert.ok(plan({ "README.md": README, "phase-1-a.md": boxes(MAX_PLAN_BOXES) }).ok);
  assert.equal(why(plan({ "README.md": README, "phase-1-a.md": boxes(MAX_PLAN_BOXES + 1) })), `phase-1-a.md has more than ${MAX_PLAN_BOXES} checkboxes.`);
  const big = "- [ ] x\n" + "y".repeat(MAX_PLAN_FILE_BYTES - 8);
  assert.ok(plan({ "README.md": README, "phase-1-a.md": big }).ok, "64 KiB exactly");
  assert.equal(why(plan({ "README.md": README, "phase-1-a.md": `${big}y` })), "phase-1-a.md is larger than 64 KiB.");
  assert.equal(why(plan({ "README.md": "r".repeat(MAX_PLAN_FILE_BYTES + 1), "phase-1-a.md": phase("A") })), "README.md is larger than 64 KiB.");
});

test("a title is returned raw; the caller masks a secret in it (`redact`) before any post (`postable`)", () => {
  const secret = `ghp_${"A1b2C3d4".repeat(5)}`;
  const result = plan({ "README.md": README, "phase-1-a.md": phase(`Rotate ${secret}`) });
  assert.ok(result.ok);
  const title = result.plan.phases[0]!.title;
  assert.ok(title.includes(secret), "the parser keeps the text: masking is the caller's");
  assert.equal(postable(title, undefined), WITHHELD, "never posted as it is");
  const stored = redact(title);
  assert.ok(!stored.includes(secret));
  assert.match(stored, /^Rotate \[REDACTED\]/);
  assert.match(postable(stored, undefined), /^Rotate \\?\[REDACTED/, "masked, it is posted");
});
