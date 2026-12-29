import assert from "node:assert/strict";
import test from "node:test";

import { parseCommand, VERB_LINES, VERBS, withoutOptions, type Command } from "../src/grammar.js";

// [the text after the prefix, what the grammar reads in it]
const TABLE: Array<[string, Command]> = [
  ["", { verb: null, options: {}, message: "" }],
  ["please add it", { verb: null, options: {}, message: "please add it" }],
  ["stop", { verb: "stop", options: {}, message: "" }],
  ["  Stop.  ", { verb: "stop", options: {}, message: "" }],
  ["STATUS?", { verb: "status", options: {}, message: "" }],
  ["help", { verb: "help", options: {}, message: "" }],
  ["HELP.", { verb: "help", options: {}, message: "" }],
  ["help me with x", { verb: null, options: {}, message: "help me with x" }],
  // a bare verb (stop, status) only when it is the whole text: with more, the text is a request
  ["stop the build, it is wrong", { verb: null, options: {}, message: "stop the build, it is wrong" }],
  ["stop using redux", { verb: null, options: {}, message: "stop using redux" }],
  ["status\nand a second line", { verb: null, options: {}, message: "status\nand a second line" }],
  ["status model=p/x", { verb: null, options: { model: "p/x" }, message: "status model=p/x" }],
  // a verb only when it is the whole first word: a word that is not one is the message's start
  ["stopping is fine", { verb: null, options: {}, message: "stopping is fine" }],
  ["stop-gap fix", { verb: null, options: {}, message: "stop-gap fix" }],
  ["please stop", { verb: null, options: {}, message: "please stop" }],
  // `retry` takes the rest as its message, bare or with text
  ["retry", { verb: "retry", options: {}, message: "" }],
  ["Retry: use the other API\nand keep the tests", { verb: "retry", options: {}, message: "use the other API\nand keep the tests" }],
  ["retry model=p/x", { verb: "retry", options: { model: "p/x" }, message: "model=p/x" }],
  ["retrying is fine", { verb: null, options: {}, message: "retrying is fine" }],
  // `pause` is bare; `resume` takes the rest as its direction, and `budget=+N` on its line
  ["pause", { verb: "pause", options: {}, message: "" }],
  ["Pause.", { verb: "pause", options: {}, message: "" }],
  ["pause the tests for now", { verb: null, options: {}, message: "pause the tests for now" }],
  ["resume", { verb: "resume", options: {}, message: "" }],
  ["resume add a test\nfor the parser", { verb: "resume", options: {}, message: "add a test\nfor the parser" }],
  ["resume budget=+10", { verb: "resume", options: { budget: 10 }, message: "budget=+10" }],
  ["resume budget=+101", { verb: "resume", options: {}, message: "budget=+101", refused: { budget: "`budget=` takes `+N`, N whole dollars from 1 to 100." } }],
  ["resume budget=+1 budget=+2", { verb: "resume", options: {}, message: "budget=+1 budget=+2", refused: { budget: "Give `budget=` once." } }],
  // `go` is bare: with more, the text is a message
  ["go", { verb: "go", options: {}, message: "" }],
  ["Go!", { verb: "go", options: {}, message: "" }],
  ["go ahead and fix it", { verb: null, options: {}, message: "go ahead and fix it" }],
  ["going with option b", { verb: null, options: {}, message: "going with option b" }],
  // `go` stays bare with its own options: `budget=N` (1 to 500, no `+`) and `gates=phase`, each once
  ["go budget=5 gates=phase", { verb: "go", options: { budget: 5, gates: "phase" }, message: "budget=5 gates=phase" }],
  ["Go gates=phase", { verb: "go", options: { gates: "phase" }, message: "gates=phase" }],
  ["go budget=500", { verb: "go", options: { budget: 500 }, message: "budget=500" }],
  ["go budget=501", { verb: "go", options: {}, message: "budget=501", refused: { budget: "`budget=` takes N, whole dollars from 1 to 500." } }],
  ["go budget=+5", { verb: "go", options: {}, message: "budget=+5", refused: { budget: "`budget=` takes N, whole dollars from 1 to 500." } }],
  ["go budget=0", { verb: "go", options: {}, message: "budget=0", refused: { budget: "`budget=` takes N, whole dollars from 1 to 500." } }],
  ["go budget=2.5", { verb: "go", options: {}, message: "budget=2.5", refused: { budget: "`budget=` takes N, whole dollars from 1 to 500." } }],
  ["go budget=5 budget=6", { verb: "go", options: {}, message: "budget=5 budget=6", refused: { budget: "Give `budget=` once." } }],
  ["go gates=step", { verb: "go", options: {}, message: "gates=step", refused: { gates: "`gates=` takes `phase`." } }],
  ["go gates=phase gates=phase", { verb: "go", options: {}, message: "gates=phase gates=phase", refused: { gates: "Give `gates=` once." } }],
  // with other words, on its line or below it, the text is a message
  ["go budget=5 and fix it", { verb: null, options: {}, message: "go budget=5 and fix it", refused: { budget: "`budget=` takes `+N`, N whole dollars from 1 to 100." } }],
  ["go budget=5\nplease", { verb: null, options: {}, message: "go budget=5\nplease", refused: { budget: "`budget=` takes `+N`, N whole dollars from 1 to 100." } }],
  ["go model=p/x", { verb: null, options: { model: "p/x" }, message: "go model=p/x" }],
  // `plan` takes the rest as its text, bare or with text; `resume budget=+N` is unchanged
  ["plan", { verb: "plan", options: {}, message: "" }],
  ["Plan: add a settings loader\nwith tests", { verb: "plan", options: {}, message: "add a settings loader\nwith tests" }],
  ["plan the migration model=p/x", { verb: "plan", options: { model: "p/x" }, message: "the migration model=p/x" }],
  ["planning is hard", { verb: null, options: {}, message: "planning is hard" }],
  ["resume budget=+5", { verb: "resume", options: { budget: 5 }, message: "budget=+5" }],
  ["resume gates=phase", { verb: "resume", options: {}, message: "gates=phase" }],
  // the options on the first line, kept in the message (a queued request reads them again)
  ["model=p/x#high fix it", { verb: null, options: { model: "p/x#high" }, message: "model=p/x#high fix it" }],
  ["fix it variant=max harness=claude-code", { verb: null, options: { variant: "max", harness: "claude-code" }, message: "fix it variant=max harness=claude-code" }],
  ["fix it\nmodel=p/x is what I'd use", { verb: null, options: {}, message: "fix it\nmodel=p/x is what I'd use" }],
  // a malformed option: refused, its value never echoed
  ["model=nope fix it", { verb: null, options: {}, message: "model=nope fix it", refused: { override: "`model=` takes provider/model or provider/model#variant (letters, digits and `._:+-`)." } }],
  ["harness=a harness=b go", { verb: null, options: {}, message: "harness=a harness=b go", refused: { harness: "Give `harness=` once." } }],
  ["variant=hi model=p/x#lo harness=x", { verb: null, options: { harness: "x" }, message: "variant=hi model=p/x#lo harness=x", refused: { override: "Give the variant once: in `model=provider/model#variant` or as `variant=`." } }],
];

test("parseCommand: the first word against the verb table, the first line's options, the rest the message", () => {
  for (const [text, want] of TABLE) assert.deepEqual(parseCommand(text), want, JSON.stringify(text));
});

test("the verb table: plan, stop, retry, pause, resume, go, status and help, each with its line", () => {
  assert.deepEqual([...VERBS], ["plan", "stop", "retry", "pause", "resume", "go", "status", "help"]);
  assert.deepEqual(VERBS.map((verb) => VERB_LINES[verb]("issue")), [
    "plan the work, ask questions, and wait for approval",
    "stop the run on this issue",
    "run a blocked or stopped task again; text after it goes to the agent",
    "pause the task; it hands off first and keeps its work",
    "continue a paused task; text after it is a new direction",
    "approve a plan, or accept the recommended answers to abox's questions",
    "show what abox is doing here",
    "list these commands",
  ]);
});

test("withoutOptions: the first line's options go, the rest of the text stays", () => {
  assert.equal(withoutOptions("budget=+10"), "");
  assert.equal(withoutOptions("budget=+10 use the new API"), "use the new API");
  assert.equal(withoutOptions("model=a/b harness=x variant=hi keep going\nbudget=+5 below stays"), "keep going\nbudget=+5 below stays");
  assert.equal(withoutOptions(""), "");
  // `go`'s own options leave the trigger's quote too
  assert.equal(withoutOptions("gates=phase"), "");
  assert.equal(withoutOptions("budget=12 gates=phase start with the API"), "start with the API");
});
